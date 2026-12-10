package system

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestValidAddress(t *testing.T) {
	good := []string{"admin@example.com", "no-reply@mail.example.com", "a.b+c@x.co"}
	bad := []string{"", "admin", "@example.com", "Admin@example.com", "a@b", "a..b@example.com",
		"../x@example.com", "a/b@example.com", "a@example..id", "a@-x.id", "a b@example.com", ".a@example.com"}
	for _, s := range good {
		if !ValidAddress(s) {
			t.Errorf("%q rejected", s)
		}
	}
	for _, s := range bad {
		if ValidAddress(s) {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestUsageAndPurge(t *testing.T) {
	root := t.TempDir()
	write := func(rel string, n int) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("example.com/admin/cur/1", 100)
	write("example.com/admin/new/2", 50)
	write("example.com/hello/cur/1", 7)

	m := &Maildirs{Root: root}
	ctx := context.Background()
	u, err := m.Usage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if u["admin@example.com"] != 150 || u["hello@example.com"] != 7 {
		t.Fatalf("usage = %v", u)
	}

	if err := m.Purge(ctx, "admin@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "example.com", "admin")); !os.IsNotExist(err) {
		t.Fatal("Maildir still there")
	}
	if _, err := os.Stat(filepath.Join(root, "example.com", "hello", "cur", "1")); err != nil {
		t.Fatal("another mailbox was touched")
	}
	if u, _ := m.Usage(ctx); u["admin@example.com"] != 0 {
		t.Fatal("usage cache not dropped after purge")
	}
	// No Maildir yet: nothing to do.
	if err := m.Purge(ctx, "new@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := m.Purge(ctx, "../example.com@x.id"); err == nil {
		t.Fatal("invalid address accepted")
	}
}

func TestPurgeRefusesSymlink(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "keep"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "example.com"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "example.com", "linked")); err != nil {
		t.Skip("symlinks not available here:", err)
	}
	m := &Maildirs{Root: root}
	if err := m.Purge(context.Background(), "linked@example.com"); err == nil {
		t.Fatal("symlink was followed")
	}
	if _, err := os.Stat(filepath.Join(outside, "keep")); err != nil {
		t.Fatal("file outside the mail root was deleted")
	}
}
