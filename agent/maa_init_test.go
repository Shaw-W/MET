//go:build windows

package main

import (
	"os"
	"testing"

	maa "github.com/MaaXYZ/maa-framework-go/v4"
)

func TestMaaInitWithLocalRuntime(t *testing.T) {
	libDir := os.Getenv("MET_TEST_MAAFW_DIR")
	if libDir == "" {
		t.Skip("MET_TEST_MAAFW_DIR not set")
	}
	if err := maa.Init(maa.WithLibDir(libDir)); err != nil {
		t.Fatalf("maa.Init(%s) failed: %v", libDir, err)
	}
	defer maa.Release()
	t.Logf("maa.Init(%s) succeeded, version=%s", libDir, maa.Version())
}
