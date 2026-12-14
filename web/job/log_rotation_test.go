package job

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/database/model"
)

func writeTestLog(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertLogContents(t *testing.T, path, expected string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != expected {
		t.Fatalf("log %s: got %q, want %q, error %v", path, data, expected, err)
	}
}

func TestProcessLogFileConsumesCompleteNewLinesAndHandlesRotation(t *testing.T) {
	setupIntegrationDB(t)
	const email = "test-user"
	seedInboundWithClient(t, "other", "prefix-"+email, 1)
	seedInboundWithClient(t, "target", email, 1)
	path := filepath.Join(t.TempDir(), "access.log")
	j := NewCheckClientIpJob()
	line := func(ip string, at time.Time) string {
		return at.Format("2006/01/02 15:04:05") + " from tcp:" + ip + ":1234 accepted tcp:example.test:80 email: " + email + "\n"
	}
	scan := func() {
		t.Helper()
		if banned, err := j.processLogFile(path); err != nil || banned {
			t.Fatalf("unexpected ban %v or error %v", banned, err)
		}
	}
	now := time.Now()
	old := line("192.0.2.1", now.Add(-10*time.Minute))
	fresh := line("192.0.2.2", now)
	writeTestLog(t, path, old+strings.TrimSuffix(fresh, "\n"))
	scan()
	if j.cursor.offset != int64(len(old)) {
		t.Fatal("partial line consumed")
	}
	writeTestLog(t, path, old+fresh)
	scan()
	if got := ipSet(readClientIps(t, email)); len(got) != 2 || got["192.0.2.2"] != now.Unix() {
		t.Fatalf("live IP or historical record missing: %+v", got)
	}
	if err := database.GetDB().Where("client_email = ?", email).Delete(&model.InboundClientIps{}).Error; err != nil {
		t.Fatal(err)
	}
	scan()
	var rows int64
	if err := database.GetDB().Model(&model.InboundClientIps{}).Count(&rows).Error; err != nil || rows != 0 {
		t.Fatalf("unchanged log was replayed: rows=%d, err=%v", rows, err)
	}
	scanAfterReset := strings.Repeat("x", 70*1024) + "\n" + line("192.0.2.3", now)
	writeTestLog(t, path, scanAfterReset)
	scan()
	if ips := ipSet(readClientIps(t, email)); len(ips) != 1 || ips["192.0.2.3"] != now.Unix() {
		t.Fatal("log refill past cursor or oversized line hid new record")
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	writeTestLog(t, path, scanAfterReset)
	if err := j.archive.appendSnapshot(path, path+".archive", &j.cursor); err == nil {
		t.Fatal("new log was truncated with an obsolete cursor")
	}
	assertLogContents(t, path, scanAfterReset)
	scan()
	if err := j.archive.appendSnapshot(path, path+".archive", &j.cursor); err != nil {
		t.Fatal(err)
	}
	assertLogContents(t, path, "")
	assertLogContents(t, path+".archive", scanAfterReset)
}

func TestColdScanDoesNotBanCurrentIPForHistoricalLog(t *testing.T) {
	setupIntegrationDB(t)
	seedInboundWithClient(t, "limited", "fixture", 1)
	path := filepath.Join(t.TempDir(), "access.log")
	now := time.Now()
	writeTestLog(t, path, now.Add(-10*time.Minute).Format("2006/01/02 15:04:05")+" from 192.0.2.1:1 accepted tcp:test:443 email: fixture\n"+
		now.Format("2006/01/02 15:04:05")+" from 192.0.2.2:2 accepted tcp:test:443 email: fixture\n")
	j := NewCheckClientIpJob()
	if banned, err := j.processLogFile(path); err != nil || banned {
		t.Fatalf("cold scan: ban=%t error=%v", banned, err)
	}
	if ips := ipSet(readClientIps(t, "fixture")); len(ips) != 2 || ips["192.0.2.2"] != now.Unix() {
		t.Fatalf("live and historical IPs missing: %+v", ips)
	}
}

func TestIncrementalIPHistoryForUnlimitedOrDisabledInbound(t *testing.T) {
	setupIntegrationDB(t)
	seedInboundWithClient(t, "unlimited", "unlimited", 0)
	seedInboundWithClient(t, "disabled", "disabled", 1)
	if err := database.GetDB().Model(&model.Inbound{}).Where("tag = ?", "disabled").Update("enable", false).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	j := NewCheckClientIpJob()
	for _, email := range []string{"unlimited", "disabled"} {
		row := seedClientIps(t, email, []IPWithTimestamp{{"192.0.2.1", now - 20}, {"192.0.2.2", now - 4000}})
		if clear, err := j.updateInboundClientIps(row, email, []IPWithTimestamp{{"192.0.2.3", now}}); err != nil || clear {
			t.Fatalf("unexpected ban or error %s: %v", email, err)
		}
		history := ipSet(readClientIps(t, email))
		if len(history) != 2 || history["192.0.2.1"] != now-20 || history["192.0.2.3"] != now {
			t.Fatalf("unexpected IP history %s: %v", email, history)
		}
	}
}

func TestRetryIPScanDoesNotReplaySuccessfulBans(t *testing.T) {
	setupIntegrationDB(t)
	db := database.GetDB()
	path := filepath.Join(t.TempDir(), "access.log")
	now := time.Now()
	var lines string
	for _, email := range []string{"ok", "retry"} {
		seedInboundWithClient(t, email, email, 1)
		seedClientIps(t, email, []IPWithTimestamp{{"192.0.2.1", now.Unix() - 20}})
		lines += now.Format("2006/01/02 15:04:05") + " from 192.0.2.2:2 accepted tcp:test:443 email: " + email + "\n"
	}
	writeTestLog(t, path, lines)
	if err := db.Exec(`CREATE TRIGGER reject_save BEFORE UPDATE ON inbound_client_ips
		WHEN NEW.client_email='retry' BEGIN SELECT RAISE(ABORT,'fixture failure'); END`).Error; err != nil {
		t.Fatal(err)
	}
	j := NewCheckClientIpJob()
	for range 2 {
		if _, err := j.processLogFile(path); err == nil || j.pending == nil || len(j.pending.remaining) != 1 {
			t.Fatalf("expected one pending save, got %v", err)
		}
		content, err := os.ReadFile(readIpLimitLogPath())
		if err != nil || strings.Count(string(content), "[LIMIT_IP]") != 1 || !strings.Contains(string(content), "Email = ok ") {
			t.Fatalf("extra ban before commit: %v %q", err, content)
		}
	}
	if err := db.Exec(`DROP TRIGGER reject_save`).Error; err != nil {
		t.Fatal(err)
	}
	if clear, err := j.processLogFile(path); err != nil || !clear || j.pending != nil {
		t.Fatalf("retry failed: %v", err)
	}
	content, err := os.ReadFile(readIpLimitLogPath())
	if err != nil || strings.Count(string(content), "[LIMIT_IP]") != 2 || strings.Count(string(content), "Email = retry ") != 1 {
		t.Fatalf("unexpected ban count after retry: %v %q", err, content)
	}
}

func TestArchiveRetriesOnlyAppendUnarchivedBytes(t *testing.T) {
	source := filepath.Join(t.TempDir(), "access.log")
	dest := source + ".backup"
	writeTestLog(t, dest, "previous\n")
	writeTestLog(t, source, "first\nsecond\n")
	info, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	cursor := accessLogCursor{file: info, offset: 6, tail: []byte("first\n")}
	var archive accessLogArchive
	for range 2 {
		if err := archive.appendSnapshot(source, dest, &cursor); err == nil {
			t.Fatal("truncated unscanned records")
		}
		assertLogContents(t, source, "first\nsecond\n")
		assertLogContents(t, dest, "previous\nfirst\n")
	}
	cursor.offset = info.Size()
	cursor.tail = []byte("second\n")
	if err := archive.appendSnapshot(source, dest, &cursor); err != nil {
		t.Fatal(err)
	}
	assertLogContents(t, source, "")
	assertLogContents(t, dest, "previous\nfirst\nsecond\n")
}

func TestLogRotationRetainsSourceUntilBackupPublished(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "current.log")
	previous := filepath.Join(dir, "previous.log")
	writeTestLog(t, source, "current")
	writeTestLog(t, previous, "previous")
	if err := rotateDailyLog(source, dir); err == nil {
		t.Fatal("publish over directory should fail")
	}
	assertLogContents(t, source, "current")
	assertLogContents(t, previous, "previous")
	if err := new(accessLogArchive).appendSnapshot(source, source, nil); err == nil {
		t.Fatal("self-copy not rejected")
	}
	assertLogContents(t, source, "current")
	if err := rotateDailyLog(source, previous); err != nil {
		t.Fatal(err)
	}
	assertLogContents(t, source, "")
	assertLogContents(t, previous, "current")
}

func TestLogSnapshotDetectsIncompleteCopyAndConcurrentlyAppendedLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access.log")
	writeTestLog(t, path, "before")
	src, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		t.Fatal(err)
	}
	dst, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	if err := copyLogSnapshot(dst, src, info); err == nil {
		t.Fatal("copy to read-only destination succeeded")
	}
	assertLogContents(t, path, "before")
	if _, err := src.WriteAt([]byte("after"), info.Size()); err != nil {
		t.Fatal(err)
	}
	if err := truncateUnchanged(src, info); err == nil {
		t.Fatal("cleared concurrent append")
	}
	assertLogContents(t, path, "beforeafter")
}
