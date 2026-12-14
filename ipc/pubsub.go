package ipc

import (
	"cmp"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	maxTopicsPerSubscription = 32
	maxRetainedTopics        = 256
	maxRetainedRuntimeTopics = 64
	maxSubscribers           = 64
	maxEventPayloadSize      = 64 << 10
	subscriberBufferSize     = 64
	pluginTopicPrefix        = "plugin."
)

var (
	ErrInvalidTopic       = errors.New("invalid event topic")
	ErrTooManyTopics      = errors.New("too many subscription topics")
	ErrTooManySubscribers = errors.New("too many active subscribers")
	ErrPayloadTooLarge    = errors.New("event payload exceeds 64 KiB")
	ErrTooManyRetained    = errors.New("too many retained event topics")
	ErrBrokerClosed       = errors.New("event broker is closed")
	ErrSubscriptionClosed = errors.New("subscription is closed")
)

// Event is one event frame. Sequence increases with each event of the
// process. Time is in Unix milliseconds. Retained marks the stored event of
// a topic that a new subscriber gets first.
type Event struct {
	Version  int             `json:"version"`
	Event    string          `json:"event"`
	Sequence uint64          `json:"seq"`
	Time     int64           `json:"time_ms"`
	Retained bool            `json:"retained,omitempty"`
	Data     json.RawMessage `json:"data"`
	encoded  []byte
}

// Subscription is a stream of events from a Broker.
type Subscription struct {
	broker *Broker
	id     uint64
	events <-chan Event
	once   sync.Once
}

// Events returns the stream. The broker closes it after an overflow event,
// or when the subscription or the broker closes.
func (s *Subscription) Events() <-chan Event { return s.events }

// Close ends the subscription. It is safe to call more than once.
func (s *Subscription) Close() {
	if s == nil || s.broker == nil {
		return
	}
	s.once.Do(func() { s.broker.unsubscribe(s.id) })
}

// Add adds topics to the subscription and queues the retained event of each
// new topic, in the order of publication. It returns the topics after the
// change.
func (s *Subscription) Add(topics []string) ([]string, error) {
	if err := checkTopics(topics); err != nil {
		return nil, err
	}
	b := s.broker
	b.mu.Lock()
	defer b.mu.Unlock()
	sub, ok := b.subscribers[s.id]
	if !ok {
		return nil, ErrSubscriptionClosed
	}
	var added []string
	for _, topic := range topics {
		if _, exists := sub.topics[topic]; !exists && !slices.Contains(added, topic) {
			added = append(added, topic)
		}
	}
	if len(sub.topics)+len(added) > maxTopicsPerSubscription {
		return nil, ErrTooManyTopics
	}
	for _, topic := range added {
		sub.topics[topic] = struct{}{}
	}
	var replay []Event
	for _, topic := range added {
		if event, ok := b.retained[topic]; ok {
			event.Retained = true
			event.encoded = nil
			replay = append(replay, event)
		}
	}
	slices.SortFunc(replay, func(a, b Event) int { return cmp.Compare(a.Sequence, b.Sequence) })
	for _, event := range replay {
		if !b.deliverLocked(s.id, sub, event) {
			return nil, ErrSubscriptionClosed
		}
	}
	return sortedTopics(sub.topics), nil
}

// Remove removes topics from the subscription. Without topics it removes
// all of them. It returns the topics after the change.
func (s *Subscription) Remove(topics []string) ([]string, error) {
	b := s.broker
	b.mu.Lock()
	defer b.mu.Unlock()
	sub, ok := b.subscribers[s.id]
	if !ok {
		return nil, ErrSubscriptionClosed
	}
	if len(topics) == 0 {
		clear(sub.topics)
	}
	for _, topic := range topics {
		delete(sub.topics, topic)
	}
	return sortedTopics(sub.topics), nil
}

type subscriber struct {
	topics map[string]struct{}
	events chan Event
}

// Broker sends events to the subscribers and keeps the latest event of each
// retained topic. Publish never waits for a subscriber. A subscriber that
// falls behind gets an overflow event, and then the broker ends its
// subscription, so it cannot block cliamp or a plugin.
type Broker struct {
	mu              sync.Mutex
	nextEvent       uint64
	nextSub         uint64
	retained        map[string]Event
	retainedRuntime int
	subscribers     map[uint64]*subscriber
	closed          bool
}

// NewBroker returns a broker with no subscribers.
func NewBroker() *Broker {
	return &Broker{
		retained:    make(map[string]Event),
		subscribers: make(map[uint64]*subscriber),
	}
}

// Publish sends data to the subscribers of topic. With retain, the broker
// also keeps the event for new subscribers.
func (b *Broker) Publish(topic string, data json.RawMessage, retain bool) error {
	if !validTopic(topic) {
		return ErrInvalidTopic
	}
	if len(data) > maxEventPayloadSize {
		return ErrPayloadTooLarge
	}
	if !json.Valid(data) {
		return errors.New("event payload is not valid JSON")
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrBrokerClosed
	}
	// Refuse before the sequence number advances, so the numbers have no gap.
	runtime := isRuntimeTopic(topic)
	if retain {
		if _, exists := b.retained[topic]; !exists {
			if runtime && b.retainedRuntime >= maxRetainedRuntimeTopics {
				return ErrTooManyRetained
			}
			if !runtime && len(b.retained)-b.retainedRuntime >= maxRetainedTopics {
				return ErrTooManyRetained
			}
		}
	}
	event := b.newEventLocked(topic, data)
	if retain {
		if _, exists := b.retained[topic]; !exists && runtime {
			b.retainedRuntime++
		}
		b.retained[topic] = event
	}
	for id, sub := range b.subscribers {
		if _, ok := sub.topics[topic]; !ok {
			continue
		}
		if event.encoded == nil {
			event.encoded = encodeEventLine(event)
		}
		b.deliverLocked(id, sub, event)
	}
	return nil
}

func (b *Broker) newEventLocked(topic string, data json.RawMessage) Event {
	b.nextEvent++
	return Event{
		Version:  ProtocolVersion,
		Event:    topic,
		Sequence: b.nextEvent,
		Time:     time.Now().UnixMilli(),
		Data:     append(json.RawMessage(nil), data...),
	}
}

// deliverLocked queues event for one subscriber. When the buffer has no room
// left, it queues the overflow event in the slot kept for it, ends the
// subscription and returns false.
func (b *Broker) deliverLocked(id uint64, sub *subscriber, event Event) bool {
	if len(sub.events) < cap(sub.events)-1 {
		sub.events <- event
		return true
	}
	overflow := b.newEventLocked(TopicOverflow, json.RawMessage(`{"resubscribe":true}`))
	select {
	case sub.events <- overflow:
	default:
	}
	delete(b.subscribers, id)
	close(sub.events)
	return false
}

// Subscribe starts a subscription to topics. The retained events of the
// topics come first, in the order of publication. An empty list starts a subscription
// that gets no events until Add.
func (b *Broker) Subscribe(topics []string) (*Subscription, error) {
	if len(topics) > 0 {
		if err := checkTopics(topics); err != nil {
			return nil, err
		}
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil, ErrBrokerClosed
	}
	if len(b.subscribers) >= maxSubscribers {
		b.mu.Unlock()
		return nil, ErrTooManySubscribers
	}
	b.nextSub++
	id := b.nextSub
	ch := make(chan Event, subscriberBufferSize)
	b.subscribers[id] = &subscriber{topics: make(map[string]struct{}), events: ch}
	b.mu.Unlock()

	s := &Subscription{broker: b, id: id, events: ch}
	if len(topics) > 0 {
		if _, err := s.Add(topics); err != nil && !errors.Is(err, ErrSubscriptionClosed) {
			s.Close()
			return nil, err
		}
	}
	return s, nil
}

// ClearPrefix removes the retained events of the topics under prefix, such
// as the namespace of a plugin. The subscribers stay connected.
func (b *Broker) ClearPrefix(prefix string) {
	b.mu.Lock()
	for topic := range b.retained {
		if strings.HasPrefix(topic, prefix) {
			delete(b.retained, topic)
			if isRuntimeTopic(topic) {
				b.retainedRuntime--
			}
		}
	}
	b.mu.Unlock()
}

// Close ends all subscriptions and refuses later calls. It is safe to call
// more than once.
func (b *Broker) Close() {
	b.mu.Lock()
	if !b.closed {
		b.closed = true
		for id, sub := range b.subscribers {
			delete(b.subscribers, id)
			close(sub.events)
		}
		clear(b.retained)
		b.retainedRuntime = 0
	}
	b.mu.Unlock()
}

func (b *Broker) unsubscribe(id uint64) {
	b.mu.Lock()
	if sub, ok := b.subscribers[id]; ok {
		delete(b.subscribers, id)
		close(sub.events)
	}
	b.mu.Unlock()
}

// isRuntimeTopic reports whether cliamp publishes topic, as opposed to a
// plugin. The runtime topics have their own retained limit, so plugins
// cannot use up the slots of the runtime.
func isRuntimeTopic(topic string) bool {
	return !strings.HasPrefix(topic, pluginTopicPrefix)
}

func checkTopics(topics []string) error {
	if len(topics) == 0 {
		return ErrInvalidTopic
	}
	if len(topics) > maxTopicsPerSubscription {
		return ErrTooManyTopics
	}
	for _, topic := range topics {
		if !validTopic(topic) {
			return ErrInvalidTopic
		}
	}
	return nil
}

func sortedTopics(set map[string]struct{}) []string {
	return slices.Sorted(maps.Keys(set))
}

func encodeEventLine(event Event) []byte {
	data, err := json.Marshal(event)
	if err != nil {
		return nil
	}
	data = append(data, '\n')
	return data[:len(data):len(data)]
}

func validTopic(topic string) bool {
	if topic == TopicOverflow {
		return false
	}
	if topic == "" || len(topic) > 256 || strings.HasPrefix(topic, ".") || strings.HasSuffix(topic, ".") || strings.Contains(topic, "..") {
		return false
	}
	for _, r := range topic {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			continue
		}
		return false
	}
	return true
}
