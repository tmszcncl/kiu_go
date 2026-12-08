//go:build darwin || linux

package pool

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestProjectRotationControlsAdmission(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	root := t.TempDir()
	a := filepath.Join(root, "a")
	sub := filepath.Join(a, "sub")
	if err := os.MkdirAll(sub, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a, ".git"), []byte("gitdir: elsewhere\n"), 0600); err != nil {
		t.Fatal(err)
	}
	b, c := filepath.Join(root, "b"), filepath.Join(root, "c")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	register := func(name, cwd string) *Registration {
		t.Helper()
		r, err := Register(ctx, state, name, "test", cwd, os.Getpid())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := r.Close(); err != nil {
				t.Error(err)
			}
		})
		return r
	}
	checkOrder := func(want ...string) {
		t.Helper()
		snapshot, err := ReadStatus(ctx, state)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, task := range snapshot.Waiting {
			got = append(got, task.Name)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("waiting order = %v, want %v", got, want)
		}
	}
	reserve := func(r *Registration) *Lease {
		t.Helper()
		lease, err := r.AcquireLease(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(lease.Close)
		// The test reserves metadata only and never starts a worker.
		if err := lease.ReserveTask(2, r); err != nil {
			t.Fatal(err)
		}
		return lease
	}
	release := func(lease *Lease) {
		t.Helper()
		if err := lease.Clear(); err != nil {
			t.Fatal(err)
		}
		lease.Close()
	}

	active := reserve(register("a1", a))
	a2 := register("a2", sub)
	register("a3", a)
	b1 := register("b1", b)
	register("b2", b)
	c1 := register("c1", c)
	checkOrder("b1", "c1", "a2", "b2", "a3")

	release(active)
	waitCtx, stopWaiting := context.WithCancel(ctx)
	defer stopWaiting()
	lease, err := a2.AcquireLease(waitCtx, stopWaiting)
	if lease != nil {
		lease.Close()
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("out-of-turn admission: lease=%v err=%v", lease, err)
	}

	release(reserve(b1))
	checkOrder("c1", "a2", "b2", "a3")
	if err := c1.Close(); err != nil {
		t.Fatal(err)
	}
	checkOrder("a2", "b2", "a3")
	release(reserve(a2))
	checkOrder("b2", "a3")
}
