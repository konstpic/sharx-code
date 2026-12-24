package xray

import (
	"os"
	"runtime"
	"sync"
	"testing"
)

func TestProcessConcurrentStatusDuringRestart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX shell")
	}
	dir := t.TempDir()
	t.Setenv("XUI_BIN_FOLDER", dir)
	t.Setenv("XUI_LOG_FOLDER", dir)
	if err := os.WriteFile(GetBinaryPath(), []byte(`#!/bin/sh
if [ "$1" = "-version" ]; then echo "Xray 1.2.3 test"; exit 0; fi
echo "starting"
exec sleep 5
`), 0700); err != nil {
		t.Fatal(err)
	}
	p := NewProcess(&Config{})
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
				p.IsRunning()
				p.GetResult()
				p.GetVersion()
				p.GetAPIPort()
				p.GetUptime()
				runtime.Gosched()
			}
		}
	})
	defer func() { close(stop); wg.Wait(); p.Stop() }()
	for range 3 {
		if err := p.Start(); err != nil {
			t.Fatal(err)
		}
		if !p.IsRunning() || p.GetErr() != nil {
			t.Fatal("expected healthy process")
		}
		if err := p.Stop(); err != nil {
			t.Fatal(err)
		}
		if p.IsRunning() || p.RunningPID() != 0 {
			t.Fatal("process remained active")
		}
	}
}
