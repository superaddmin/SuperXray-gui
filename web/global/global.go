// Package global provides global variables and interfaces for accessing web and subscription servers.
package global

import (
	"context"
	"sync"
	_ "unsafe"

	"github.com/robfig/cron/v3"
)

var (
	serverMu  sync.RWMutex
	webServer WebServer
	subServer SubServer
)

// WebServer interface defines methods for accessing the web server instance.
type WebServer interface {
	GetCron() *cron.Cron     // Get the cron scheduler
	GetCtx() context.Context // Get the server context
	GetWSHub() any           // Get the WebSocket hub (using any to avoid circular dependency)
}

// SubscriptionListenerState describes the listener belonging to a particular server instance.
type SubscriptionListenerState uint32

const (
	SubscriptionUnavailable SubscriptionListenerState = iota
	SubscriptionDisabled
	SubscriptionListening
)

// SubServer interface defines methods for accessing the subscription server instance.
type SubServer interface {
	GetCtx() context.Context // Get the server context
	ListenerState() SubscriptionListenerState
}

// SetWebServer sets the global web server instance.
func SetWebServer(s WebServer) {
	serverMu.Lock()
	webServer = s
	serverMu.Unlock()
}

// GetWebServer returns the global web server instance.
func GetWebServer() WebServer {
	serverMu.RLock()
	s := webServer
	serverMu.RUnlock()
	return s
}

// SetSubServer sets the global subscription server instance.
func SetSubServer(s SubServer) {
	serverMu.Lock()
	subServer = s
	serverMu.Unlock()
}

// GetSubServer returns the global subscription server instance.
func GetSubServer() SubServer {
	serverMu.RLock()
	s := subServer
	serverMu.RUnlock()
	return s
}
