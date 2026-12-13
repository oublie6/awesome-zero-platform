package nacos

import (
	"fmt"
	"sync"

	"github.com/nacos-group/nacos-sdk-go/v2/vo"
	configurator "github.com/zeromicro/go-zero/core/configcenter"
)

type configReader interface {
	GetConfig(vo.ConfigParam) (string, error)
	ListenConfig(vo.ConfigParam) error
	CancelListenConfig(vo.ConfigParam) error
}

// validatedSubscriber supplies only validated last-good text to go-zero.
// It must be closed before the owning Nacos client.
type validatedSubscriber struct {
	client    configReader
	param     vo.ConfigParam
	validate  func(string) bool
	mu        sync.RWMutex
	update    sync.Mutex
	value     string
	listening bool
	closed    bool
}

func (s *validatedSubscriber) Value() (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed || s.value == "" {
		return "", fmt.Errorf("Nacos configuration unavailable")
	}
	return s.value, nil
}

func (s *validatedSubscriber) apply(value string, listener func()) {
	s.update.Lock()
	defer s.update.Unlock()
	s.mu.Lock()
	if s.closed || value == s.value || !s.validate(value) {
		s.mu.Unlock()
		return
	}
	s.value = value
	s.mu.Unlock()
	listener()
}

func (s *validatedSubscriber) AddListener(listener func()) error {
	s.mu.Lock()
	if s.closed || s.listening {
		s.mu.Unlock()
		return fmt.Errorf("Nacos configuration listener unavailable")
	}
	s.listening = true
	s.param.OnChange = func(_, _, _, data string) {
		s.apply(data, listener)
	}
	param := s.param
	s.mu.Unlock()
	if err := s.client.ListenConfig(param); err != nil {
		return fmt.Errorf("Nacos configuration subscription failed")
	}
	// Close the gap between the first fetch and subscription.
	if current, err := s.client.GetConfig(param); err == nil {
		s.apply(current, listener)
	}
	return nil
}

func (s *validatedSubscriber) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	listening, param := s.listening, s.param
	s.mu.Unlock()
	if listening {
		if err := s.client.CancelListenConfig(param); err != nil {
			return fmt.Errorf("Nacos configuration unsubscribe failed")
		}
	}
	s.update.Lock()
	s.update.Unlock()
	return nil
}

// NewConfigCenter adapts Nacos to the actual go-zero configcenter API.
// Consumers must treat returned snapshots as immutable. Only business
// parameters should be watched; resource and credential changes need restart.
func NewConfigCenter[T any](c *Client, dataID, group, format string, validate func(T) error) (configurator.Configurator[T], func() error, error) {
	if c == nil || c.config == nil || dataID == "" || group == "" || validate == nil {
		return nil, nil, fmt.Errorf("invalid Nacos configuration center")
	}
	load, ok := configurator.Unmarshaler(format)
	if !ok {
		return nil, nil, fmt.Errorf("invalid Nacos configuration format")
	}
	valid := func(raw string) bool {
		var value T
		return raw != "" && load([]byte(raw), &value) == nil && validate(value) == nil
	}
	param := vo.ConfigParam{DataId: dataID, Group: group}
	raw, err := c.config.GetConfig(param)
	if err != nil || !valid(raw) {
		return nil, nil, fmt.Errorf("initial Nacos configuration invalid or unavailable")
	}
	sub := &validatedSubscriber{client: c.config, param: param, value: raw, validate: valid}
	center, err := configurator.NewConfigCenter[T](configurator.Config{Type: format, Log: false}, sub)
	if err != nil {
		_ = sub.Close()
		return nil, nil, fmt.Errorf("initialize Nacos configuration center failed")
	}
	return center, sub.Close, nil
}
