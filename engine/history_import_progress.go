package main

import (
	"io"
	"os"
	"time"

	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/backuppb"
)

// Byte counts refer to the current pass over the archive. Record counts are
// updated only after the corresponding row or frame has been processed.
type historyImportProgress struct {
	Stage    string `json:"stage"`
	Done     int64  `json:"done"`
	Total    int64  `json:"total"`
	Chats    int64  `json:"chats"`
	Items    int64  `json:"items"`
	RowsOnly bool   `json:"rowsOnly,omitempty"`
}

type historyImportMeter struct {
	historyImportProgress
	last    time.Time
	publish func(historyImportProgress)
}

func (m *historyImportMeter) report(stage string, done, total int64) {
	changed := stage != m.Stage
	m.Stage, m.Done, m.Total = stage, done, total
	if changed || time.Since(m.last) >= 250*time.Millisecond {
		m.publish(m.historyImportProgress)
		m.last = time.Now()
	}
}

func (m *historyImportMeter) counted(read signalFrameSource) signalFrameSource {
	return func(visit func(*backuppb.Frame) error) error {
		err := read(func(frame *backuppb.Frame) error {
			if err := visit(frame); err != nil {
				return err
			}
			switch frame.Item.(type) {
			case *backuppb.Frame_Chat:
				m.Chats++
			case *backuppb.Frame_ChatItem:
				m.Items++
			default:
				return nil
			}
			m.report(m.Stage, m.Done, m.Total)
			return nil
		})
		if err == nil {
			m.report("saving", 0, 0)
		}
		return err
	}
}

func (a *account) startFileImport(owner string, rowsOnly bool) *historyImportMeter {
	m := &historyImportMeter{publish: func(p historyImportProgress) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.state.Owner == owner {
			if p.Stage == "" && a.state.FileImport.Stage != "" {
				a.state.Revision++
			}
			a.state.FileImport = p
		}
	}}
	m.RowsOnly = rowsOnly
	m.report("preparing", 0, 0)
	return m
}

// Both archive readers continue to inspect the original file's metadata.
type countedImportFile struct {
	file  *os.File
	meter *historyImportMeter
}

func (f countedImportFile) Stat() (os.FileInfo, error) { return f.file.Stat() }
func (f countedImportFile) Read(p []byte) (int, error) {
	n, err := f.file.Read(p)
	if n > 0 {
		f.meter.report(f.meter.Stage, f.meter.Done+int64(n), f.meter.Total)
	}
	return n, err
}

type importSourceFile interface {
	io.Reader
	Stat() (os.FileInfo, error)
}
