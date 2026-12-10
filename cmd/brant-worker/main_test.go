package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

// signalChild is the environment variable that makes the test binary the worker under test.
const signalChild = "BRANT_WORKER_SIGNAL_TEST_CHILD"

// The first SIGTERM starts the graceful stop and does not end the process; a second one ends it at
// once, also while the graceful stop is still under way (here: a stop that would take a minute).
func TestASecondSignalEndsTheWorkerAtOnce(t *testing.T) {
	if os.Getenv(signalChild) == "1" {
		ctx, stop := stopOnSignal()
		defer stop()
		fmt.Println("ready")
		<-ctx.Done()
		fmt.Println("stopping")
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	child := exec.Command(os.Args[0], "-test.run=^TestASecondSignalEndsTheWorkerAtOnce$")
	child.Env = append(os.Environ(), signalChild+"=1")
	out, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = child.Process.Kill() }()
	lines := make(chan string, 4)
	go func() {
		s := bufio.NewScanner(out)
		for s.Scan() {
			lines <- s.Text()
		}
		close(lines)
	}()
	expect := func(want string) {
		t.Helper()
		select {
		case got := <-lines:
			if got != want {
				t.Fatalf("the worker said %q, want %q", got, want)
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("the worker did not say %q", want)
		}
	}
	expect("ready")
	if err = child.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	expect("stopping")
	if err = child.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- child.Wait() }()
	select {
	case err = <-ended:
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatalf("the worker ended with %v", err)
		}
		if ws, ok := exit.Sys().(syscall.WaitStatus); !ok || !ws.Signaled() || ws.Signal() != syscall.SIGTERM {
			t.Fatalf("the worker ended with %v, not by the second SIGTERM", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the second SIGTERM did not end the worker")
	}
}
