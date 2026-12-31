package main

import (
	"context"
	"testing"
)

func TestCLIStandaloneCommands(t *testing.T) {
	if code := run(context.Background(), []string{"version"}); code != 0 {
		t.Fatalf("version got exit %d, want 0", code)
	}
	if code := run(context.Background(), []string{"help"}); code != 0 {
		t.Fatalf("help got exit %d, want 0", code)
	}
	tmp := t.TempDir()
	if code := run(context.Background(), []string{"make:migration", "--dir=" + tmp, "init_schema"}); code != 0 {
		t.Fatalf("make:migration got exit %d, want 0", code)
	}
	if code := run(context.Background(), []string{"unknown-cmd"}); code != 2 {
		t.Fatalf("unknown-cmd got exit %d, want 2", code)
	}
	// Standalone CLI has no compiled DB driver, so migrate must fail cleanly with non-zero code.
	if code := run(context.Background(), []string{"migrate", "--dir=" + tmp}); code == 0 {
		t.Fatal("expected non-zero exit when running migrate without compiled driver")
	}
}
