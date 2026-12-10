package service

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/web/global"
)

// DependencyReport contains only bounded status codes suitable for public monitoring.
type DependencyReport struct {
	Status       string `json:"status"`
	CheckedAt    string `json:"checkedAt"`
	Database     string `json:"database"`
	Xray         string `json:"xray"`
	Subscription string `json:"subscription"`
}

// CheckDependencies checks the current database and the processes owned by this panel.
func CheckDependencies(ctx context.Context) DependencyReport {
	report := DependencyReport{
		Status:       "degraded",
		Database:     databaseReadiness(ctx),
		Xray:         "unavailable",
		Subscription: "unavailable",
	}
	if (&XrayService{}).IsXrayRunning() {
		report.Xray = "running"
	} else if isManuallyStopped.Load() {
		report.Xray = "stopped_by_admin"
	}
	if server := global.GetSubServer(); server != nil {
		switch server.ListenerState() {
		case global.SubscriptionListening:
			report.Subscription = "listening"
		case global.SubscriptionDisabled:
			report.Subscription = "disabled"
		}
	}
	if report.Database == "ready" && report.Xray != "unavailable" && report.Subscription != "unavailable" {
		report.Status = "ready"
	}
	report.CheckedAt = time.Now().UTC().Format(time.RFC3339)
	return report
}

const databaseProbeTimeout = time.Second

type databaseProbe struct {
	done   chan struct{}
	status string // Published by closing done.
}

var databaseProbeMu sync.Mutex
var activeDatabaseProbe *databaseProbe

func databaseReadiness(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, databaseProbeTimeout)
	defer cancel()
	if ctx.Err() != nil {
		return "timeout"
	}
	release, ok := database.TryAcquireReadLease()
	if !ok {
		return "maintenance"
	}
	databaseProbeMu.Lock()
	probe := activeDatabaseProbe
	if probe == nil {
		probe = &databaseProbe{done: make(chan struct{})}
		activeDatabaseProbe = probe
		go probe.run(release)
	} else {
		release()
	}
	databaseProbeMu.Unlock()
	select {
	case <-ctx.Done():
		return "timeout"
	case <-probe.done:
		return probe.status
	}
}

// SQLite may finish its native busy handler after the context deadline. A single
// worker owns the read lease until the driver returns; callers wait independently.
func (p *databaseProbe) run(release func()) {
	ctx, cancel := context.WithTimeout(context.Background(), databaseProbeTimeout)
	defer cancel()
	p.status = queryDatabaseReadiness(ctx)
	databaseProbeMu.Lock()
	activeDatabaseProbe = nil
	release()
	close(p.done)
	databaseProbeMu.Unlock()
}

func queryDatabaseReadiness(ctx context.Context) string {
	db := database.GetDB()
	if db == nil {
		return "unavailable"
	}
	pool, err := db.DB()
	if err != nil {
		return "unavailable"
	}
	var exists bool
	err = pool.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM settings)").Scan(&exists)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "timeout"
	}
	if err != nil {
		return "unavailable"
	}
	return "ready"
}
