package job

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/superaddmin/SuperXray-gui/v2/logger"
	"github.com/superaddmin/SuperXray-gui/v2/util/pathutil"
	"github.com/superaddmin/SuperXray-gui/v2/xray"
)

// ClearLogsJob clears old log files to prevent disk space issues.
type ClearLogsJob struct{}

// NewClearLogsJob creates a new log cleanup job instance.
func NewClearLogsJob() *ClearLogsJob {
	return new(ClearLogsJob)
}

// Serialize the hourly append and the daily rotation of the persistent log.
var logRotationMu sync.Mutex

// An external writer can keep appending during rotation. Remember the synced
// prefix while retaining the source, then append only the delta on retry.
type accessLogArchive struct {
	accessLogCursor
	destination os.FileInfo
}

func (a *accessLogArchive) appendSnapshot(source, destination string, scanned *accessLogCursor) error {
	logRotationMu.Lock()
	defer logRotationMu.Unlock()
	src, err := pathutil.OpenFileUnder(filepath.Dir(source), source, os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || (scanned != nil && !scanned.matches(src, info)) {
		return errors.New("access log changed since scan")
	}
	if info.Size() == 0 {
		*a = accessLogArchive{}
		return nil
	}
	end := info.Size()
	if scanned != nil {
		end = scanned.offset
	}
	next := accessLogCursor{file: info, offset: end, tail: make([]byte, min(64, end))}
	if _, err := src.ReadAt(next.tail, end-int64(len(next.tail))); err != nil {
		return err
	}
	dst, err := pathutil.OpenFileUnder(filepath.Dir(destination), destination, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	before, err := dst.Stat()
	if err != nil {
		return errors.Join(err, dst.Close())
	}
	if !before.Mode().IsRegular() || os.SameFile(before, info) {
		return errors.Join(errors.New("invalid access log archive"), dst.Close())
	}
	start := int64(0)
	if a.destination != nil && os.SameFile(a.destination, before) && a.destination.Size() == before.Size() && a.offset <= end && a.matches(src, info) {
		start = a.offset
	}
	written, err := io.CopyN(dst, io.NewSectionReader(src, start, end-start), end-start)
	if err == nil {
		err = dst.Sync()
	}
	var after os.FileInfo
	if err == nil {
		after, err = dst.Stat()
	}
	if err != nil {
		// Roll back only our own append. Leave unknown external writes intact.
		if current, statErr := dst.Stat(); statErr == nil && current.Size() == before.Size()+written {
			err = errors.Join(err, dst.Truncate(before.Size()))
		}
		return errors.Join(err, dst.Close())
	}
	// Save progress before the final check, including failures after Sync.
	*a = accessLogArchive{accessLogCursor: next, destination: after}
	if err := dst.Close(); err != nil {
		return err
	}
	if end != info.Size() || !next.matches(src, info) {
		return errors.New("access log has unscanned or changed data")
	}
	if err := truncateUnchanged(src, info); err != nil {
		return err
	}
	*a = accessLogArchive{}
	return nil
}

func copyLogSnapshot(dst, src *os.File, info os.FileInfo) error {
	if _, err := io.CopyN(dst, src, info.Size()); err != nil {
		return err
	}
	if err := dst.Sync(); err != nil {
		return err
	}
	return checkLogUnchanged(src, info)
}

func checkLogUnchanged(src *os.File, info os.FileInfo) error {
	after, err := src.Stat()
	if err != nil {
		return err
	}
	if after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		return errors.New("log changed during rotation")
	}
	return nil
}

func truncateUnchanged(src *os.File, info os.FileInfo) error {
	if err := checkLogUnchanged(src, info); err != nil {
		return err
	}
	return src.Truncate(0)
}

// Publish a complete, synced snapshot before truncating the same source handle.
func rotateDailyLog(source, previous string) error {
	src, err := pathutil.OpenFileUnder(filepath.Dir(source), source, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("log is not a regular file")
	}
	if previous != "" {
		dir := filepath.Dir(previous)
		tmp, err := os.CreateTemp(dir, ".rotation-*")
		if err != nil {
			return err
		}
		defer os.Remove(tmp.Name())
		if err := errors.Join(copyLogSnapshot(tmp, src, info), tmp.Close()); err != nil {
			return err
		}
		if err := os.Rename(tmp.Name(), previous); err != nil {
			return err
		}
	}
	return truncateUnchanged(src, info)
}

func (j *ClearLogsJob) Run() {
	logRotationMu.Lock()
	defer logRotationMu.Unlock()
	for _, pair := range []struct{ current, previous string }{
		{xray.GetIPLimitLogPath(), ""},
		{xray.GetIPLimitBannedLogPath(), xray.GetIPLimitBannedPrevLogPath()},
		{xray.GetAccessPersistentLogPath(), xray.GetAccessPersistentPrevLogPath()},
	} {
		if err := rotateDailyLog(pair.current, pair.previous); err != nil {
			logger.Warning("Failed to rotate log, source retained:", pair.current, err)
		}
	}
}
