package injects

import (
	"testing"
	"time"
)

type registeringService struct{ register func() }

func (s *registeringService) Register() error { s.register(); return nil }

type registeredService struct{}

func TestRegressionActionAllowsCallbackRegistration(t *testing.T) {
	c := NewInjects()
	c.Register(&registeringService{register: func() { c.Register(&registeredService{}) }})
	done := make(chan error, 1)
	go func() { done <- c.Action() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Action deadlocked when a callback registered another service")
	}
}
