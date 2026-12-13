package redissession

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/oublie6/awesome-zero-platform/server/foundation/cache"
	"github.com/oublie6/awesome-zero-platform/server/platform/authn"
	"github.com/redis/go-redis/v9"
	zeroredis "github.com/zeromicro/go-zero/core/stores/redis"
	zerotrace "github.com/zeromicro/go-zero/core/trace"
	"go.opentelemetry.io/otel/codes"
)

type Store struct {
	client  *redis.Client
	managed *zeroredis.Redis
	prefix  string
	now     func() time.Time
}

// New accepts the go-zero client for normal commands while retaining the
// native client for WATCH transactions. The optional argument preserves
// existing adapter tests and native-only nonzero-DB compatibility.
func New(client *redis.Client, prefix string, goZero ...*zeroredis.Redis) (*Store, error) {
	if client == nil {
		return nil, fmt.Errorf("redis client is required")
	}
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		prefix = "authn:session:"
	}
	var managed *zeroredis.Redis
	if len(goZero) > 0 {
		managed = goZero[0]
	}
	cache.AddTraceHook(client)
	return &Store{client: client, managed: managed, prefix: prefix, now: time.Now}, nil
}

func (s *Store) Create(ctx context.Context, session authn.Session) error {
	// Any concurrent account-wide revoke makes a session carrying the
	// previous epoch fail closed on its next read/refresh.
	epoch, err := s.getAccountEpoch(ctx, session.AccountID)
	if err != nil {
		return err
	}
	session.RevocationEpoch = epoch
	payload, ttl, err := s.encode(session)
	if err != nil {
		return err
	}
	// go-zero PipelinedCtx preserves sub-second TTL and emits a Redis span.
	// SetnxExCtx accepts only whole seconds and would change session expiry.
	var created bool
	if s.managed != nil {
		var cmd *redis.BoolCmd
		err = s.managed.PipelinedCtx(ctx, func(pipe redis.Pipeliner) error {
			cmd = pipe.SetNX(ctx, s.key(session.ID), payload, ttl)
			return nil
		})
		if err == nil {
			created, err = cmd.Result()
		}
	} else {
		created, err = s.client.SetNX(ctx, s.key(session.ID), payload, ttl).Result()
	}
	if err != nil {
		return err
	}
	if !created {
		return authn.ErrSessionConflict
	}
	return nil
}

func (s *Store) Get(ctx context.Context, sessionID string) (authn.Session, error) {
	var raw []byte
	var err error
	if s.managed != nil {
		var value string
		value, err = s.managed.GetCtx(ctx, s.key(sessionID))
		raw = []byte(value)
	} else {
		raw, err = s.client.Get(ctx, s.key(sessionID)).Bytes()
	}
	if errors.Is(err, redis.Nil) || (err == nil && len(raw) == 0) {
		return authn.Session{}, authn.ErrSessionNotFound
	}
	if err != nil {
		return authn.Session{}, err
	}

	var session authn.Session
	if err := json.Unmarshal(raw, &session); err != nil {
		return authn.Session{}, fmt.Errorf("decode session: %w", err)
	}
	if session.ID != sessionID || !session.ExpiresAt.After(s.now().UTC()) {
		if s.managed != nil {
			_, _ = s.managed.DelCtx(ctx, s.key(sessionID))
		} else {
			_ = s.client.Del(ctx, s.key(sessionID)).Err()
		}
		return authn.Session{}, authn.ErrSessionNotFound
	}
	epoch, err := s.getAccountEpoch(ctx, session.AccountID)
	if err != nil {
		return authn.Session{}, err
	}
	if session.RevocationEpoch != epoch {
		return authn.Session{}, authn.ErrSessionNotFound
	}
	return session, nil
}

// GetForAccount is used only after the WebSocket handshake has already
// authenticated the AccountID/SessionID pair. Batch the session and account
// epoch lookups into one Redis pipeline without an authorization cache.
// Reject a mismatched AccountID even when the session key itself exists.
func (s *Store) GetForAccount(ctx context.Context, sessionID, accountID string) (authn.Session, error) {
	if s == nil || s.client == nil || strings.TrimSpace(sessionID) == "" || strings.TrimSpace(accountID) == "" {
		return authn.Session{}, authn.ErrSessionNotFound
	}
	var sessionCommand, epochCommand *redis.StringCmd
	commands := func(pipe redis.Pipeliner) error {
		sessionCommand = pipe.Get(ctx, s.key(sessionID))
		epochCommand = pipe.Get(ctx, s.accountEpochKey(accountID))
		return nil
	}
	var err error
	if s.managed != nil {
		err = s.managed.PipelinedCtx(ctx, commands)
	} else {
		_, err = s.client.Pipelined(ctx, commands)
	}
	// A missing epoch is the initial version zero and a missing session
	// is a normal invalidated socket. Other Redis errors fail closed.
	if err != nil && !errors.Is(err, redis.Nil) {
		return authn.Session{}, err
	}
	raw, err := sessionCommand.Bytes()
	if errors.Is(err, redis.Nil) {
		return authn.Session{}, authn.ErrSessionNotFound
	}
	if err != nil {
		return authn.Session{}, err
	}
	var session authn.Session
	if err = json.Unmarshal(raw, &session); err != nil {
		return authn.Session{}, fmt.Errorf("decode realtime session: %w", err)
	}
	if session.ID != sessionID || session.AccountID != accountID ||
		!session.ExpiresAt.After(s.now().UTC()) {
		return authn.Session{}, authn.ErrSessionNotFound
	}
	epoch, err := epochCommand.Int64()
	if errors.Is(err, redis.Nil) {
		epoch = 0
	} else if err != nil {
		return authn.Session{}, err
	}
	if epoch < 0 || session.RevocationEpoch != epoch {
		return authn.Session{}, authn.ErrSessionNotFound
	}
	return session, nil
}

func (s *Store) Rotate(ctx context.Context, sessionID, currentDigest, nextDigest string, nextExpiresAt time.Time) (authn.Session, error) {
	// WATCH is intentionally native. Add the missing span around its entire
	// atomic rotation, without recording session keys or token digests.
	ctx, span := zerotrace.TracerFromContext(ctx).Start(ctx, "redis.watch.rotate")
	defer span.End()
	key := s.key(sessionID)
	var updated authn.Session

	err := s.client.Watch(ctx, func(tx *redis.Tx) error {
		raw, err := tx.Get(ctx, key).Bytes()
		if errors.Is(err, redis.Nil) {
			return authn.ErrSessionNotFound
		}
		if err != nil {
			return err
		}

		var session authn.Session
		if err := json.Unmarshal(raw, &session); err != nil {
			return fmt.Errorf("decode session: %w", err)
		}
		if session.ID != sessionID || session.RefreshDigest != currentDigest || !session.ExpiresAt.After(s.now().UTC()) {
			return authn.ErrInvalidRefresh
		}
		epoch, err := s.getAccountEpoch(ctx, session.AccountID)
		if err != nil {
			return err
		}
		if session.RevocationEpoch != epoch {
			return authn.ErrInvalidRefresh
		}

		session.RefreshDigest = nextDigest
		session.ExpiresAt = nextExpiresAt.UTC()
		payload, ttl, err := s.encode(session)
		if err != nil {
			return err
		}

		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.Set(ctx, key, payload, ttl)
			return nil
		})
		if err != nil {
			return err
		}
		updated = session
		return nil
	}, key)
	if err != nil {
		span.SetStatus(codes.Error, "session rotation failed")
		span.RecordError(errors.New("session rotation failed"))
	}
	if errors.Is(err, redis.TxFailedErr) {
		return authn.Session{}, authn.ErrSessionConflict
	}
	if err != nil {
		return authn.Session{}, err
	}
	return updated, nil
}

func (s *Store) Revoke(ctx context.Context, sessionID string) error {
	var deleted int64
	var err error
	if s.managed != nil {
		var n int
		n, err = s.managed.DelCtx(ctx, s.key(sessionID))
		deleted = int64(n)
	} else {
		deleted, err = s.client.Del(ctx, s.key(sessionID)).Result()
	}
	if err != nil {
		return err
	}
	if deleted == 0 {
		return authn.ErrSessionNotFound
	}
	return nil
}

func (s *Store) encode(session authn.Session) ([]byte, time.Duration, error) {
	if strings.TrimSpace(session.ID) == "" || strings.TrimSpace(session.AccountID) == "" || strings.TrimSpace(session.RefreshDigest) == "" {
		return nil, 0, fmt.Errorf("session id, account id, and refresh digest are required")
	}
	ttl := session.ExpiresAt.Sub(s.now().UTC())
	if ttl <= 0 {
		return nil, 0, authn.ErrSessionNotFound
	}
	payload, err := json.Marshal(session)
	if err != nil {
		return nil, 0, fmt.Errorf("encode session: %w", err)
	}
	return payload, ttl, nil
}

// The epoch persists while old tokens can exist, independently of SCAN.
func (s *Store) accountEpochKey(accountID string) string {
	return s.prefix + "account-epoch:" + accountID
}
func (s *Store) getAccountEpoch(ctx context.Context, accountID string) (int64, error) {
	if strings.TrimSpace(accountID) == "" {
		return 0, fmt.Errorf("account ID required for session epoch")
	}
	epoch, err := s.client.Get(ctx, s.accountEpochKey(accountID)).Int64()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if epoch < 0 {
		return 0, fmt.Errorf("invalid account session epoch")
	}
	return epoch, nil
}
func (s *Store) key(sessionID string) string {
	return s.prefix + strings.TrimSpace(sessionID)
}
