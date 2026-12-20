package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// SSEEvent is pushed to authenticated web UI clients on live host, monitor, or incident updates.
type SSEEvent struct {
	Type       string `json:"type"`
	HostID     string `json:"host_id,omitempty"`
	MonitorID  string `json:"monitor_id,omitempty"`
	IncidentID string `json:"incident_id,omitempty"`
	EventKind  string `json:"event_kind,omitempty"`
	TS         int64  `json:"ts"`
}

// EventBroker fans out live events to connected SSE clients without blocking publishers.
type EventBroker struct {
	mu      sync.RWMutex
	clients map[chan SSEEvent]struct{}
}

// NewEventBroker creates a new SSE broker.
func NewEventBroker() *EventBroker {
	return &EventBroker{
		clients: make(map[chan SSEEvent]struct{}),
	}
}

// Publish sends ev to all connected clients, dropping for slow consumers.
func (b *EventBroker) Publish(ev SSEEvent) {
	if ev.TS == 0 {
		ev.TS = time.Now().Unix()
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	for ch := range b.clients {
		select {
		case ch <- ev:
		default:
		}
	}
}

// Subscribe registers a new client channel and returns an unsubscribe cleanup func.
func (b *EventBroker) Subscribe() (chan SSEEvent, func()) {
	ch := make(chan SSEEvent, 16)
	b.mu.Lock()
	b.clients[ch] = struct{}{}
	b.mu.Unlock()

	return ch, func() {
		b.mu.Lock()
		delete(b.clients, ch)
		b.mu.Unlock()
	}
}

// ServeHTTP handles GET /api/v1/events.
func (b *EventBroker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch, unsub := b.Subscribe()
	defer unsub()

	// Send initial connected event
	_, _ = fmt.Fprintf(w, "event: connected\ndata: {\"ts\":%d}\n\n", time.Now().Unix())
	flusher.Flush()

	keepalive := time.NewTicker(25 * time.Second)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-keepalive.C:
			_, _ = fmt.Fprintf(w, ": ping %d\n\n", time.Now().Unix())
			flusher.Flush()
		case ev := <-ch:
			data, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, data)
			flusher.Flush()
		}
	}
}
