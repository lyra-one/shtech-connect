package lock

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestLockHolderHelper runs only inside the subprocess spawned by TestLockReacquiredAfterOwnerKilled.
func TestLockHolderHelper(t *testing.T) {
	lockPath := os.Getenv("SHTECH_TEST_LOCK_PATH")
	if lockPath == "" {
		return
	}
	l, ok, err := Acquire(lockPath)
	if err != nil || !ok {
		t.Fatalf("helper failed to acquire lock: ok=%v err=%v", ok, err)
	}
	defer l.Release()
	_, _ = os.Stdout.WriteString("LOCKED\n")
	time.Sleep(30 * time.Second)
}

func TestLockReacquiredAfterOwnerKilled(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "shtech-connect.lock")
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockHolderHelper$")
	cmd.Env = append(os.Environ(), "SHTECH_TEST_LOCK_PATH="+lockPath)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || line != "LOCKED\n" {
		_ = cmd.Process.Kill()
		t.Fatalf("helper did not report LOCKED: line=%q err=%v", line, err)
	}

	// While child holds lock, acquiring must report busy (false, nil).
	if l, ok, err := Acquire(lockPath); err != nil || ok {
		if l != nil {
			l.Release()
		}
		_ = cmd.Process.Kill()
		t.Fatalf("expected lock to be held by child, got ok=%v err=%v", ok, err)
	}

	// Simulate crash / forced kill.
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()

	var acquired bool
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		l, ok, err := Acquire(lockPath)
		if err != nil {
			t.Fatalf("Acquire after kill error: %v", err)
		}
		if ok {
			acquired = true
			l.Release()
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !acquired {
		t.Fatal("failed to reacquire lock after owner process was killed")
	}
}
