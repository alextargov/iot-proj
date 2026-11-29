package pubsub

import (
	"sync"

	"github.com/sirupsen/logrus"
)

// DeviceStatusEvent is the payload published when a device's status changes.
type DeviceStatusEvent struct {
	DeviceID string
	Status   string
	TenantID string
}

// wildcardKey is used to register subscribers that want status events for ALL
// devices (i.e. the device list view). A per-device subscriber registers under
// its deviceID; a wildcard subscriber receives every device's status change.
const wildcardKey = "*"

// DeviceStatusPubSub is an in-memory fan-out for device status changes. It
// mirrors MetricPubSub but carries status events and supports a wildcard
// subscription for consumers that track all devices at once.
type DeviceStatusPubSub struct {
	mu          sync.RWMutex
	subscribers map[string]map[chan *DeviceStatusEvent]struct{}
	log         *logrus.Logger
}

func NewDeviceStatusPubSub(log *logrus.Logger) *DeviceStatusPubSub {
	return &DeviceStatusPubSub{
		subscribers: make(map[string]map[chan *DeviceStatusEvent]struct{}),
		log:         log,
	}
}

// Subscribe registers a subscriber for a specific device. An empty deviceID
// subscribes to status changes for all devices.
func (ps *DeviceStatusPubSub) Subscribe(deviceID string) <-chan *DeviceStatusEvent {
	key := deviceID
	if key == "" {
		key = wildcardKey
	}
	return ps.subscribeKey(key)
}

func tenantStatusKey(tenantID, deviceID string) string {
	return "tenant:" + tenantID + ":" + deviceID
}

// SubscribeTenant never receives another workspace's wildcard events.
func (ps *DeviceStatusPubSub) SubscribeTenant(tenantID, deviceID string) <-chan *DeviceStatusEvent {
	return ps.subscribeKey(tenantStatusKey(tenantID, deviceID))
}

func (ps *DeviceStatusPubSub) subscribeKey(key string) <-chan *DeviceStatusEvent {

	ps.mu.Lock()
	defer ps.mu.Unlock()

	ch := make(chan *DeviceStatusEvent, 10)

	if ps.subscribers[key] == nil {
		ps.subscribers[key] = make(map[chan *DeviceStatusEvent]struct{})
	}
	ps.subscribers[key][ch] = struct{}{}

	ps.log.WithField("deviceId", key).Debug("New device status subscription")
	return ch
}

// Unsubscribe removes and closes a subscriber's channel.
func (ps *DeviceStatusPubSub) Unsubscribe(deviceID string, ch <-chan *DeviceStatusEvent) {
	key := deviceID
	if key == "" {
		key = wildcardKey
	}
	ps.unsubscribeKey(key, ch)
}

func (ps *DeviceStatusPubSub) UnsubscribeTenant(tenantID, deviceID string, ch <-chan *DeviceStatusEvent) {
	ps.unsubscribeKey(tenantStatusKey(tenantID, deviceID), ch)
}

func (ps *DeviceStatusPubSub) unsubscribeKey(key string, ch <-chan *DeviceStatusEvent) {

	ps.mu.Lock()
	defer ps.mu.Unlock()

	if subs, ok := ps.subscribers[key]; ok {
		for subCh := range subs {
			if subCh == ch {
				close(subCh)
				delete(subs, subCh)
				break
			}
		}
		if len(subs) == 0 {
			delete(ps.subscribers, key)
		}
	}

	ps.log.WithField("deviceId", key).Debug("Device status subscription removed")
}

// Publish fans a status change out to that device's subscribers and to any
// wildcard subscribers. Full subscriber channels are skipped (non-blocking).
func (ps *DeviceStatusPubSub) Publish(deviceID, status string) {
	ps.PublishForTenant("", deviceID, status)
}

func (ps *DeviceStatusPubSub) PublishForTenant(tenantID, deviceID, status string) {
	event := &DeviceStatusEvent{DeviceID: deviceID, Status: status, TenantID: tenantID}

	ps.mu.RLock()
	defer ps.mu.RUnlock()

	ps.deliver(ps.subscribers[deviceID], event)
	ps.deliver(ps.subscribers[wildcardKey], event)
	if tenantID != "" {
		ps.deliver(ps.subscribers[tenantStatusKey(tenantID, deviceID)], event)
		ps.deliver(ps.subscribers[tenantStatusKey(tenantID, "")], event)
	}
}

func (ps *DeviceStatusPubSub) deliver(subs map[chan *DeviceStatusEvent]struct{}, event *DeviceStatusEvent) {
	for ch := range subs {
		select {
		case ch <- event:
		default:
			ps.log.WithField("deviceId", event.DeviceID).Warn("Subscriber channel full, dropping status event")
		}
	}
}
