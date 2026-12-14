package nacos

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/nacos-group/nacos-sdk-go/v2/vo"
	configurator "github.com/zeromicro/go-zero/core/configcenter"
)

type configReader interface {
	GetConfig(vo.ConfigParam) (string, error)
	ListenConfig(vo.ConfigParam) error
	CancelListenConfig(vo.ConfigParam) error
}

// Installation callbacks cannot synchronously invoke user code under lifecycle.
// Bound the temporary buffer; on overflow fail subscription rather than lose
// an unvalidated event that might contain the last valid configuration.
const maxInstallEvents = 64

type configObservation struct {
	generation uint64
	value      string
}

// validatedSubscriber supplies only validated last-good text to go-zero.
// It must be closed before the owning Nacos client.
type validatedSubscriber struct {
	client   configReader
	param    vo.ConfigParam
	validate func(string) bool

	// lifecycle serializes SDK installation and removal, never user validation.
	lifecycle       sync.Mutex
	mu              sync.Mutex
	value           string
	observed        uint64
	accepted        uint64
	listening       bool
	installing      bool
	pending         []configObservation
	installOverflow bool
	closed          bool
	closeErr        error
	notifying       bool
	notifyPending   bool
}

func (s *validatedSubscriber) Value() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.value == "" {
		return "", fmt.Errorf("Nacos configuration unavailable")
	}
	return s.value, nil
}

func (s *validatedSubscriber) applyWatch(value string, listener func()) {
	s.mu.Lock()
	if s.closed || s.installOverflow {
		s.mu.Unlock()
		return
	}
	s.observed++
	event := configObservation{generation: s.observed, value: value}
	if s.installing {
		if len(s.pending) == maxInstallEvents {
			s.installOverflow = true
		} else {
			s.pending = append(s.pending, event)
		}
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	s.apply(event, false, listener)
}

func (s *validatedSubscriber) apply(event configObservation, catchup bool, listener func()) {
	// Invalid observations fence stale catch-up reads, not valid watch events.
	// Validation is always outside both internal locks.
	if !s.validate(event.value) {
		return
	}
	s.mu.Lock()
	if s.closed || s.installOverflow || event.generation < s.accepted || (catchup && event.generation != s.observed) {
		s.mu.Unlock()
		return
	}
	s.accepted = event.generation
	if event.value == s.value {
		s.mu.Unlock()
		return
	}
	s.value = event.value
	s.notifyPending = true
	if s.notifying {
		s.mu.Unlock()
		return
	}
	s.notifying = true
	s.mu.Unlock()

	// go-zero reads Value in its notification. Serialize notifications so an
	// older decode cannot overwrite a newer one. Close never waits for a
	// callback that might itself be calling Close.
	for {
		s.mu.Lock()
		if s.closed || !s.notifyPending {
			s.notifying = false
			s.mu.Unlock()
			return
		}
		s.notifyPending = false
		s.mu.Unlock()
		listener()
	}
}

func (s *validatedSubscriber) AddListener(listener func()) error {
	s.lifecycle.Lock()
	s.mu.Lock()
	if s.closed || s.listening {
		s.mu.Unlock()
		s.lifecycle.Unlock()
		return fmt.Errorf("Nacos configuration listener unavailable")
	}
	s.listening, s.installing = true, true
	generation := s.observed
	s.param.OnChange = func(_, _, _, data string) {
		s.applyWatch(data, listener)
	}
	param := s.param
	s.mu.Unlock()
	err := s.client.ListenConfig(param)
	s.mu.Lock()
	s.installing = false
	if err != nil {
		s.installOverflow = true
	}
	pending, overflow := s.pending, s.installOverflow
	s.pending = nil
	s.mu.Unlock()
	s.lifecycle.Unlock()
	if err != nil || overflow {
		// Cancel even when SDK installation has an ambiguous outcome. The
		// owner remains reserved if cancellation fails.
		_ = s.Close()
		return fmt.Errorf("Nacos configuration subscription failed")
	}
	for _, event := range pending {
		s.apply(event, false, listener)
	}
	if current, err := s.client.GetConfig(param); err == nil {
		s.apply(configObservation{generation: generation, value: current}, true, listener)
	}
	return nil
}

func (s *validatedSubscriber) Close() error {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return s.closeErr
	}
	s.closed = true
	listening, param := s.listening, s.param
	s.mu.Unlock()
	if listening {
		if err := s.client.CancelListenConfig(param); err != nil {
			s.closeErr = fmt.Errorf("Nacos configuration unsubscribe failed")
		}
	}
	return s.closeErr
}

// NewConfigCenter adapts Nacos to the actual go-zero configcenter API.
// Consumers must treat returned snapshots as immutable. Only business
// parameters should be watched; resource and credential changes need restart.
func NewConfigCenter[T any](c *Client, dataID, group, format string, validate func(T) error) (configurator.Configurator[T], func() error, error) {
	if c == nil || c.config == nil || dataID == "" || group == "" || validate == nil {
		return nil, nil, fmt.Errorf("invalid Nacos configuration center")
	}
	format = strings.ToLower(strings.TrimSpace(format))
	valid, err := configValidator(format, validate)
	if err != nil {
		return nil, nil, err
	}
	param := vo.ConfigParam{DataId: dataID, Group: group}
	key := configKey{dataID: dataID, group: group}
	// Reserve the key before external calls, then release the client lock.
	// A validator may close the client or unsubscribe another key.
	sub := &validatedSubscriber{client: c.config, param: param, validate: valid}
	c.configMu.Lock()
	if c.configClosed {
		c.configMu.Unlock()
		return nil, nil, fmt.Errorf("Nacos config client closed")
	}
	if c.subscriptions[key] != nil {
		c.configMu.Unlock()
		return nil, nil, fmt.Errorf("Nacos configuration already subscribed")
	}
	if c.subscriptions == nil {
		c.subscriptions = make(map[configKey]*validatedSubscriber)
	}
	c.subscriptions[key] = sub
	c.configMu.Unlock()

	closeSubscription := func() error {
		err := sub.Close()
		c.configMu.Lock()
		if err == nil && c.subscriptions[key] == sub {
			delete(c.subscriptions, key)
		}
		c.configMu.Unlock()
		return err
	}

	raw, err := readInitialConfig(c.config, param, valid, 5, 200*time.Millisecond)
	if err != nil {
		_ = closeSubscription()
		return nil, nil, err
	}
	sub.mu.Lock()
	if sub.closed {
		sub.mu.Unlock()
		_ = closeSubscription()
		return nil, nil, fmt.Errorf("Nacos config client closed")
	}
	sub.value = raw
	sub.mu.Unlock()
	center, err := configurator.NewConfigCenter[T](configurator.Config{Type: format, Log: false}, sub)
	if err != nil {
		_ = closeSubscription()
		return nil, nil, fmt.Errorf("initialize Nacos configuration center failed")
	}
	if _, err := sub.Value(); err != nil {
		_ = closeSubscription()
		return nil, nil, err
	}
	return center, closeSubscription, nil
}

// Match the pinned go-zero Configurator decoding semantics, including raw
// strings. Do not accept a type the framework cannot represent.
func configValidator[T any](format string, validate func(T) error) (func(string) bool, error) {
	load, ok := configurator.Unmarshaler(format)
	if !ok || validate == nil {
		return nil, fmt.Errorf("invalid Nacos configuration format or validator")
	}
	var zero T
	typ := reflect.TypeOf(zero)
	if typ == nil {
		return nil, fmt.Errorf("unsupported Nacos configuration type")
	}
	switch typ.Kind() {
	case reflect.String:
		if _, ok := any("").(T); !ok {
			return nil, fmt.Errorf("unsupported Nacos configuration type")
		}
	case reflect.Struct, reflect.Array, reflect.Slice:
	default:
		return nil, fmt.Errorf("unsupported Nacos configuration type")
	}
	return func(raw string) bool {
		if strings.TrimSpace(raw) == "" {
			return false
		}
		var value T
		if typ.Kind() == reflect.String {
			value = any(raw).(T)
		} else if err := load([]byte(raw), &value); err != nil {
			return false
		}
		return validate(value) == nil
	}, nil
}

// Nacos may acknowledge publication before its query cache is refreshed.
// Retry only missing/unavailable reads. A nonempty invalid configuration
// fails immediately; never start from an unvalidated or stale local snapshot.
// The SDK controls individual RPC deadlines, and the attempt count is bounded.
func readInitialConfig(reader configReader, param vo.ConfigParam, valid func(string) bool, attempts int, delay time.Duration) (string, error) {
	for i := 0; i < attempts; i++ {
		raw, err := reader.GetConfig(param)
		if err == nil && strings.TrimSpace(raw) != "" {
			if !valid(raw) {
				return "", fmt.Errorf("initial Nacos configuration failed validation")
			}
			return raw, nil
		}
		if i+1 < attempts {
			time.Sleep(delay)
		}
	}
	return "", fmt.Errorf("initial Nacos configuration unavailable after bounded reads")
}
