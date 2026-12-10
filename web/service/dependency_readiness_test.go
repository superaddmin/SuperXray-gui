package service

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/web/global"
)

type testSubscriptionListener struct {
	state global.SubscriptionListenerState
}

func (s testSubscriptionListener) GetCtx() context.Context                         { return context.Background() }
func (s testSubscriptionListener) ListenerState() global.SubscriptionListenerState { return s.state }

func TestDependencyReadinessRespectsConfiguredStopsAndDatabaseFailures(t *testing.T) {
	setupSettingServiceTestDB(t)
	previousServer := global.GetSubServer()
	t.Cleanup(func() { global.SetSubServer(previousServer) })
	oldStop := isManuallyStopped.Swap(true)
	t.Cleanup(func() { isManuallyStopped.Store(oldStop) })
	global.SetSubServer(testSubscriptionListener{global.SubscriptionDisabled})
	report := CheckDependencies(t.Context())
	if report.Status != "ready" || report.Database != "ready" || report.Subscription != "disabled" ||
		report.Xray != "stopped_by_admin" {
		t.Fatalf("intentional stops: %+v", report)
	}
	isManuallyStopped.Store(false)
	global.SetSubServer(testSubscriptionListener{global.SubscriptionListening})
	report = CheckDependencies(t.Context())
	if report.Status != "degraded" || report.Xray != "unavailable" || report.Subscription != "listening" {
		t.Fatalf("missing expected core: %+v", report)
	}
	expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if report := CheckDependencies(expired); report.Database != "timeout" || report.Status != "degraded" {
		t.Fatalf("expired probe: %+v", report)
	}
	if err := database.CloseDB(); err != nil {
		t.Fatal(err)
	}
	if report := CheckDependencies(t.Context()); report.Database != "unavailable" || report.Status != "degraded" {
		t.Fatalf("closed database: %+v", report)
	}
}

func TestFailedExplicitXrayStartReportsUnavailableAndAllowsRetry(t *testing.T) {
	setupSettingServiceTestDB(t)
	oldStop := isManuallyStopped.Swap(true)
	oldPending := isNeedXrayRestart.Swap(false)
	previous := global.GetSubServer()
	t.Cleanup(func() {
		isManuallyStopped.Store(oldStop)
		isNeedXrayRestart.Store(oldPending)
		global.SetSubServer(previous)
	})
	global.SetSubServer(testSubscriptionListener{global.SubscriptionDisabled})
	repo := newFakeSettingRepository()
	if err := repo.Save("xrayTemplateConfig", "{"); err != nil {
		t.Fatal(err)
	}
	xray := &XrayService{settingService: *NewSettingService(repo)}
	if err := xray.RestartXray(true); err == nil {
		t.Fatal("explicit start accepted an invalid template")
	}
	report := CheckDependencies(t.Context())
	if report.Status != "degraded" || report.Xray != "unavailable" || !xray.IsNeedRestartAndSetFalse() {
		t.Fatalf("failed explicit start still classified as a deliberate stop or blocked retry: %+v", report)
	}
}

func TestDatabaseReadinessBoundsConcurrentChecksWhileSQLiteIsBusy(t *testing.T) {
	setupSettingServiceTestDB(t)
	pool, err := database.GetDB().DB()
	if err != nil {
		t.Fatal(err)
	}
	// An exclusive rollback-journal writer blocks SQLite reads in its native busy handler.
	// A context deadline alone cannot interrupt all driver calls in this state.
	if _, err := pool.Exec("PRAGMA journal_mode = DELETE"); err != nil {
		t.Fatal(err)
	}
	locker, err := pool.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer locker.Close()
	if _, err := locker.ExecContext(t.Context(), "BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	unlock := sync.OnceFunc(func() {
		if _, err := locker.ExecContext(context.Background(), "ROLLBACK"); err != nil {
			t.Errorf("unlock SQLite: %v", err)
		}
	})
	defer unlock()
	const requests = 12
	results := make(chan string, requests)
	ctx := t.Context()
	for range requests {
		go func() { results <- databaseReadiness(ctx) }()
	}
	deadline := time.After(2 * time.Second)
	for range requests {
		select {
		case status := <-results:
			if status != "timeout" {
				t.Fatalf("blocked read reported %q", status)
			}
		case <-deadline:
			t.Fatal("HTTP probe budget exceeded under SQLite's five-second busy timeout")
		}
	}
	if used := pool.Stats().InUse; used > 2 {
		t.Fatalf("opened %d connections for one writer and concurrent probes; want at most 2", used)
	}
	// Queue maintenance while the native read may still be in flight.
	releaseReader := database.AcquireReadLease()
	maintained := make(chan struct{})
	go func() {
		release := database.AcquireMaintenance()
		release()
		close(maintained)
	}()
	finishMaintenance := sync.OnceFunc(func() {
		unlock()
		releaseReader()
		<-maintained
	})
	defer finishMaintenance()
	for end := time.Now().Add(time.Second); ; {
		release, ok := database.TryAcquireReadLease()
		if !ok {
			break
		}
		release()
		if time.Now().After(end) {
			t.Fatal("maintenance did not queue for a write lease")
		}
		time.Sleep(time.Millisecond)
	}
	if status := databaseReadiness(ctx); status != "maintenance" {
		t.Fatalf("pending maintenance reported %q", status)
	}
	finishMaintenance()
	for end := time.Now().Add(6 * time.Second); time.Now().Before(end); {
		if databaseReadiness(ctx) == "ready" {
			return
		}
	}
	t.Fatal("database readiness did not recover after releasing the writer")
}
