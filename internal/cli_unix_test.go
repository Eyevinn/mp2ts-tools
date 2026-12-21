//go:build unix

package internal

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestInterruptContext runs the test binary again as a program that is told
// to end twice: the first signal ends the context, the second the program.
func TestInterruptContext(t *testing.T) {
	if os.Getenv("MP2TS_INTERRUPT_CHILD") == "1" {
		ctx, stop := InterruptContext()
		defer stop()
		_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
		<-ctx.Done()
		fmt.Println("the first signal ended the context")
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
			_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
			time.Sleep(10 * time.Millisecond)
		}
		fmt.Println("the second signal did not end the program")
		os.Exit(3)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestInterruptContext$")
	cmd.Env = append(os.Environ(), "MP2TS_INTERRUPT_CHILD=1")
	out, err := cmd.Output()
	if !strings.Contains(string(out), "the first signal ended the context") {
		t.Errorf("output %q", out)
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("error %v, want the program ended by a signal", err)
	}
	if ws, ok := exit.Sys().(syscall.WaitStatus); !ok || !ws.Signaled() || ws.Signal() != syscall.SIGTERM {
		t.Errorf("%v (output %q), want the program ended by SIGTERM", err, out)
	}
}

// TestCreateOutputNamedPipe writes to a named pipe whose reader has ended:
// the write fails instead of blocking.
func TestCreateOutputNamedPipe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.fifo")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skip(err)
	}
	go func() {
		if r, err := os.Open(path); err == nil {
			_ = r.Close()
		}
	}()
	f, err := CreateOutput(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	written := make(chan error, 1)
	go func() {
		buf := make([]byte, 1<<16)
		for range 1000 {
			if _, err := f.Write(buf); err != nil {
				written <- err
				return
			}
		}
		written <- nil
	}()
	select {
	case err := <-written:
		if !errors.Is(err, syscall.EPIPE) {
			t.Errorf("error %v, want %v", err, syscall.EPIPE)
		}
	case <-time.After(5 * time.Second):
		t.Error("the write blocks")
	}
}
