package pubsub

import (
	"testing"

	"github.com/sirupsen/logrus"
)

func TestWorkspaceStatusSubscriptionsAreIsolated(t *testing.T) {
	ps := NewDeviceStatusPubSub(logrus.New())
	own := ps.SubscribeTenant("own", "")
	foreign := ps.SubscribeTenant("foreign", "")
	specific := ps.SubscribeTenant("own", "device")
	ps.PublishForTenant("own", "device", "ACTIVE")
	for _, ch := range []<-chan *DeviceStatusEvent{own, specific} {
		select {
		case event := <-ch:
			if event.TenantID != "own" || event.DeviceID != "device" {
				t.Fatal("wrong scoped payload")
			}
		default:
			t.Fatal("missing own-workspace status event")
		}
	}
	select {
	case <-foreign:
		t.Fatal("foreign workspace received event")
	default:
	}
	ps.Publish("device", "ERROR")
	select {
	case <-own:
		t.Fatal("unscoped event delivered to workspace")
	default:
	}
	ps.UnsubscribeTenant("own", "", own)
	if _, open := <-own; open {
		t.Fatal("unsubscribe did not close channel")
	}
}
