package filewatch

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nextpkg/typedcfg"
)

func TestAtomicReplacementNotification(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"Port":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	cm, err := typedcfg.Load[struct{ Port int }](path, Option(path), typedcfg.WithPollInterval(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := cm.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := os.WriteFile(path+".new", []byte(`{"Port":2}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".new", path); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && cm.Get().Port != 2 {
		time.Sleep(time.Millisecond)
	}
	if cm.Get().Port != 2 {
		t.Fatal("event not delivered")
	}
}

func TestEmptyPathRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"Port":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := typedcfg.Load[struct{ Port int }](path, Option("   ")); err == nil {
		t.Fatal("expected error for blank filewatch path")
	}
}

func TestKubernetesConfigMapDataSymlinkSwap(t *testing.T) {
	dir := t.TempDir()
	v1 := filepath.Join(dir, "..2026_11_30_01")
	if err := os.Mkdir(v1, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v1, "config.json"), []byte(`{"Port":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	dataLink := filepath.Join(dir, "..data")
	if err := os.Symlink("..2026_11_30_01", dataLink); err != nil {
		t.Fatal(err)
	}
	cfgLink := filepath.Join(dir, "config.json")
	if err := os.Symlink(filepath.Join("..data", "config.json"), cfgLink); err != nil {
		t.Fatal(err)
	}

	cm, err := typedcfg.Load[struct{ Port int }](cfgLink, Option(cfgLink), typedcfg.WithPollInterval(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := cm.Close(); err != nil {
			t.Error(err)
		}
	}()
	if cm.Get().Port != 1 {
		t.Fatalf("expected initial Port=1, got %d", cm.Get().Port)
	}

	v2 := filepath.Join(dir, "..2026_11_30_02")
	if err := os.Mkdir(v2, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v2, "config.json"), []byte(`{"Port":2}`), 0600); err != nil {
		t.Fatal(err)
	}
	tmpLink := filepath.Join(dir, "..data_tmp")
	if err := os.Symlink("..2026_11_30_02", tmpLink); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmpLink, dataLink); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && cm.Get().Port != 2 {
		time.Sleep(5 * time.Millisecond)
	}
	if cm.Get().Port != 2 {
		t.Fatal("..data symlink swap did not trigger reload")
	}
}
