package kafka

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	kafkago "github.com/segmentio/kafka-go"
	"github.com/segmentio/kafka-go/sasl"
	"github.com/segmentio/kafka-go/sasl/plain"
	"github.com/segmentio/kafka-go/sasl/scram"
)

type ConsumerConfig struct {
	Brokers               []string
	Topic                 string
	Group                 string
	Optional              bool             `json:",optional"`
	OffsetReset           string           `json:",default=earliest"`
	NetworkTimeout        time.Duration    `json:",default=5s"`
	HandlerTimeout        time.Duration    `json:",default=10s"`
	ShutdownTimeout       time.Duration    `json:",default=30s"`
	SessionTimeout        time.Duration    `json:",default=30s"`
	HeartbeatInterval     time.Duration    `json:",default=3s"`
	RebalanceTimeout      time.Duration    `json:",default=30s"`
	MaxAssignedPartitions int              `json:",default=32"`
	MaxConcurrentHandlers int              `json:",default=8"`
	ReaderQueueCapacity   int              `json:",default=1"`
	FetchMaxBytes         int              `json:",default=1048576"`
	Retry                 RetryConfig      `json:",optional"`
	DeadLetter            DeadLetterConfig `json:",optional"`
	Security              ConsumerSecurity `json:",optional"`
}

type RetryConfig struct {
	MaxAttempts    int           `json:",default=3"`
	InitialBackoff time.Duration `json:",default=1s"`
	MaxBackoff     time.Duration `json:",default=5s"`
}

type DeadLetterConfig struct {
	Enabled bool   `json:",optional"`
	Topic   string `json:",optional"`
}

type ConsumerSecurity struct {
	TLS         bool   `json:",optional"`
	CAFile      string `json:",optional"`
	CertFile    string `json:",optional"`
	KeyFile     string `json:",optional"`
	SASL        string `json:",optional"`
	UsernameEnv string `json:",optional"`
	PasswordEnv string `json:",optional"`
}

var (
	validTopic     = regexp.MustCompile("^[a-zA-Z0-9._-]{1,249}$")
	validGroup     = regexp.MustCompile("^[a-zA-Z0-9._-]{1,249}$")
	validSecretEnv = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]*$")
)

func (c ConsumerConfig) Prepare() ConsumerConfig {
	c.Brokers = append([]string(nil), c.Brokers...)
	if c.OffsetReset == "" {
		c.OffsetReset = "earliest"
	}
	if c.NetworkTimeout == 0 {
		c.NetworkTimeout = 5 * time.Second
	}
	if c.HandlerTimeout == 0 {
		c.HandlerTimeout = 10 * time.Second
	}
	if c.ShutdownTimeout == 0 {
		c.ShutdownTimeout = 30 * time.Second
	}
	if c.SessionTimeout == 0 {
		c.SessionTimeout = 30 * time.Second
	}
	if c.HeartbeatInterval == 0 {
		c.HeartbeatInterval = 3 * time.Second
	}
	if c.RebalanceTimeout == 0 {
		c.RebalanceTimeout = 30 * time.Second
	}
	if c.MaxAssignedPartitions == 0 {
		c.MaxAssignedPartitions = 32
	}
	if c.MaxConcurrentHandlers == 0 {
		c.MaxConcurrentHandlers = min(8, c.MaxAssignedPartitions)
	}
	if c.ReaderQueueCapacity == 0 {
		c.ReaderQueueCapacity = 1
	}
	if c.FetchMaxBytes == 0 {
		c.FetchMaxBytes = 1 << 20
	}
	if c.Retry.MaxAttempts == 0 {
		c.Retry.MaxAttempts = 3
	}
	if c.Retry.InitialBackoff == 0 {
		c.Retry.InitialBackoff = time.Second
	}
	if c.Retry.MaxBackoff == 0 {
		c.Retry.MaxBackoff = 5 * time.Second
	}
	return c
}

func (c ConsumerConfig) Validate() error {
	c = c.Prepare()
	if len(c.Brokers) == 0 || len(c.Brokers) > 32 || !validTopic.MatchString(c.Topic) || c.Topic == "." || c.Topic == ".." || !validGroup.MatchString(c.Group) {
		return errors.New("invalid Kafka consumer topic, group or brokers")
	}
	seen := make(map[string]bool, len(c.Brokers))
	for _, broker := range c.Brokers {
		host, port, err := net.SplitHostPort(broker)
		n, portErr := strconv.Atoi(port)
		if err != nil || portErr != nil || host == "" || strings.ContainsAny(host, " /\t\r\n") || n < 1 || n > 65535 || seen[strings.ToLower(broker)] {
			return errors.New("invalid or duplicate Kafka consumer broker")
		}
		seen[strings.ToLower(broker)] = true
	}
	if c.OffsetReset != "earliest" && c.OffsetReset != "latest" {
		return errors.New("invalid Kafka offset reset policy")
	}
	if c.NetworkTimeout < time.Second || c.NetworkTimeout > 30*time.Second ||
		c.HandlerTimeout <= 0 || c.HandlerTimeout > 5*time.Minute ||
		c.ShutdownTimeout < c.HandlerTimeout+2*c.NetworkTimeout || c.ShutdownTimeout > 10*time.Minute ||
		c.SessionTimeout < 6*time.Second || c.SessionTimeout > 5*time.Minute ||
		c.HeartbeatInterval <= 0 || c.HeartbeatInterval > c.SessionTimeout/3 ||
		c.RebalanceTimeout < c.SessionTimeout || c.RebalanceTimeout > 5*time.Minute {
		return errors.New("invalid Kafka consumer time limits")
	}
	if c.MaxAssignedPartitions < 1 || c.MaxAssignedPartitions > 256 ||
		c.MaxConcurrentHandlers < 1 || c.MaxConcurrentHandlers > c.MaxAssignedPartitions ||
		c.ReaderQueueCapacity != 1 || c.FetchMaxBytes < 1024 || c.FetchMaxBytes > 16<<20 ||
		int64(c.MaxAssignedPartitions)*int64(c.FetchMaxBytes) > 256<<20 {
		return errors.New("invalid Kafka consumer resource limits")
	}
	if c.Retry.MaxAttempts < 1 || c.Retry.MaxAttempts > 10 || c.Retry.InitialBackoff <= 0 ||
		c.Retry.MaxBackoff < c.Retry.InitialBackoff || c.Retry.MaxBackoff > time.Minute {
		return errors.New("invalid Kafka consumer retry policy")
	}
	if c.DeadLetter.Enabled && (!validTopic.MatchString(c.DeadLetter.Topic) || c.DeadLetter.Topic == c.Topic || c.DeadLetter.Topic == "." || c.DeadLetter.Topic == "..") {
		return errors.New("invalid Kafka dead letter topic")
	}
	_, _, err := c.Security.build()
	return err
}

// Identity detects exact duplicate subscriptions in one resource owner.
// Different bootstrap addresses can still identify the same physical cluster.
func (c ConsumerConfig) Identity() string {
	brokers := append([]string(nil), c.Brokers...)
	for i := range brokers {
		brokers[i] = strings.ToLower(brokers[i])
	}
	sort.Strings(brokers)
	return strings.Join(brokers, ",") + "/" + c.Topic + "/" + c.Group
}

func (s ConsumerSecurity) build() (*tls.Config, sasl.Mechanism, error) {
	var tlsConfig *tls.Config
	if s.TLS {
		tlsConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		if s.CAFile != "" {
			pem, err := os.ReadFile(s.CAFile)
			if err != nil {
				return nil, nil, errors.New("Kafka CA unavailable")
			}
			roots := x509.NewCertPool()
			if !roots.AppendCertsFromPEM(pem) {
				return nil, nil, errors.New("invalid Kafka CA")
			}
			tlsConfig.RootCAs = roots
		}
		if s.CertFile != "" || s.KeyFile != "" {
			if s.CertFile == "" || s.KeyFile == "" {
				return nil, nil, errors.New("incomplete Kafka client certificate")
			}
			cert, err := tls.LoadX509KeyPair(s.CertFile, s.KeyFile)
			if err != nil {
				return nil, nil, errors.New("invalid Kafka client certificate")
			}
			tlsConfig.Certificates = []tls.Certificate{cert}
		}
	} else if s.CAFile != "" || s.CertFile != "" || s.KeyFile != "" || s.SASL != "" {
		return nil, nil, errors.New("Kafka security requires TLS")
	}
	if s.SASL == "" {
		if s.UsernameEnv != "" || s.PasswordEnv != "" {
			return nil, nil, errors.New("Kafka credentials require SASL")
		}
		return tlsConfig, nil, nil
	}
	if !validSecretEnv.MatchString(s.UsernameEnv) || !validSecretEnv.MatchString(s.PasswordEnv) {
		return nil, nil, errors.New("invalid Kafka credential reference")
	}
	user, userOK := os.LookupEnv(s.UsernameEnv)
	pass, passOK := os.LookupEnv(s.PasswordEnv)
	if !userOK || !passOK || user == "" || pass == "" {
		return nil, nil, errors.New("Kafka credentials unavailable")
	}
	var mechanism sasl.Mechanism
	var err error
	switch s.SASL {
	case "PLAIN":
		mechanism = plain.Mechanism{Username: user, Password: pass}
	case "SCRAM-SHA-256":
		mechanism, err = scram.Mechanism(scram.SHA256, user, pass)
	case "SCRAM-SHA-512":
		mechanism, err = scram.Mechanism(scram.SHA512, user, pass)
	default:
		return nil, nil, errors.New("unsupported Kafka SASL mechanism")
	}
	if err != nil {
		return nil, nil, errors.New("invalid Kafka credentials")
	}
	return tlsConfig, mechanism, nil
}

// kafka-go's legacy Dialer authenticates over Conn before the group installs
// request deadlines. Apply a fallback deadline on socket I/O when the SDK has
// not set one. Explicit coordinator join/sync deadlines remain authoritative.
type boundedConn struct {
	net.Conn
	timeout     time.Duration
	mu          sync.Mutex
	read, write time.Time
}

func (c *boundedConn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.read, c.write = t, t
	return c.Conn.SetDeadline(t)
}

func (c *boundedConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.read = t
	return c.Conn.SetReadDeadline(t)
}

func (c *boundedConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.write = t
	return c.Conn.SetWriteDeadline(t)
}

func (c *boundedConn) Read(p []byte) (int, error) {
	c.mu.Lock()
	if c.read.IsZero() {
		_ = c.Conn.SetReadDeadline(time.Now().Add(c.timeout))
	}
	c.mu.Unlock()
	return c.Conn.Read(p)
}

func (c *boundedConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	if c.write.IsZero() {
		_ = c.Conn.SetWriteDeadline(time.Now().Add(c.timeout))
	}
	c.mu.Unlock()
	return c.Conn.Write(p)
}

func (c ConsumerConfig) clients(ctx context.Context) (*kafkago.Dialer, *kafkago.Transport, error) {
	tlsConfig, mechanism, err := c.Security.build()
	if err != nil {
		return nil, nil, err
	}
	dial := &net.Dialer{Timeout: c.NetworkTimeout, KeepAlive: 30 * time.Second}
	dialer := &kafkago.Dialer{
		Timeout:       c.NetworkTimeout,
		TLS:           tlsConfig,
		SASLMechanism: mechanism,
		DialFunc: func(ctx context.Context, network, address string) (net.Conn, error) {
			conn, err := dial.DialContext(ctx, network, address)
			if err != nil {
				return nil, err
			}
			return &boundedConn{Conn: conn, timeout: c.NetworkTimeout}, nil
		},
	}
	topics := []string{c.Topic}
	if c.DeadLetter.Enabled {
		topics = append(topics, c.DeadLetter.Topic)
	}
	transport := &kafkago.Transport{
		DialTimeout: c.NetworkTimeout, TLS: tlsConfig, SASL: mechanism,
		MetadataTopics: topics, Context: ctx,
	}
	return dialer, transport, nil
}
