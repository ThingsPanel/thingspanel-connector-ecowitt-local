package main

import (
	"context"
	"fmt"
	"sync"
	"time"
)

const minimumGatewayInterval = 60 * time.Second

// One bounded in-process cache per authorized HTTP origin, shared by discovery
// and all bound children. Failed requests also consume the rate-limit window.
// Deployment must still isolate each gateway/tenant and avoid multiple workers
// polling the same gateway; an in-process limiter cannot police other clients.
type gatewaySnapshots struct {
	mu       sync.Mutex
	byOrigin map[string]*gatewaySnapshot
	now      func() time.Time
}

type gatewaySnapshot struct {
	mu    sync.Mutex
	last  time.Time
	items []remoteDevice
	err   error
}

func newGatewaySnapshots() *gatewaySnapshots {
	return &gatewaySnapshots{byOrigin: make(map[string]*gatewaySnapshot), now: time.Now}
}

func (s *gatewaySnapshots) devices(ctx context.Context, c *serviceClient) ([]remoteDevice, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	entry := s.byOrigin[c.baseURL]
	if entry == nil {
		// Explicit bounded deployment size rather than evicting a live rate
		// limiter and inadvertently triggering another request.
		if len(s.byOrigin) >= 256 {
			s.mu.Unlock()
			return nil, fmt.Errorf("gateway snapshot capacity reached")
		}
		entry = &gatewaySnapshot{}
		s.byOrigin[c.baseURL] = entry
	}
	s.mu.Unlock()
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if entry.last.IsZero() || s.now().Sub(entry.last) >= minimumGatewayInterval {
		entry.last = s.now()
		// Normalize parsed device identities to suffixes in the shared cache.
		// The requesting access's station is attached only to a private copy.
		source := *c
		source.station = ""
		entry.items, entry.err = source.devices(ctx)
		if entry.err != nil {
			entry.items = nil
		}
	}
	if entry.err != nil {
		return nil, entry.err
	}
	out := make([]remoteDevice, len(entry.items))
	for i, d := range entry.items {
		d.ID = c.station + d.ID
		d.Value = clone(d.Value)
		out[i] = d
	}
	return out, nil
}
