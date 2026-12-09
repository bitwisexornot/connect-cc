package tool

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestNewProject(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	directory := filepath.Join(parent, "hello-world")
	if err := Run(t.Context(), []string{"new", directory}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"CMakeLists.txt", "proto/greet/v1/greet.proto", "src/main.cc", ".gitignore"} {
		if _, err := os.Stat(filepath.Join(directory, path)); err != nil {
			t.Fatal(err)
		}
	}
	// Existing user work must survive a second invocation unchanged.
	sentinel := filepath.Join(directory, "src", "main.cc")
	if err := os.WriteFile(sentinel, []byte("user edits"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := Run(t.Context(), []string{"new", directory}, io.Discard, io.Discard)
	if !errors.Is(err, os.ErrExist) {
		t.Fatalf("second new error = %v, want ErrExist", err)
	}
	data, err := os.ReadFile(sentinel)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "user edits" {
		t.Fatalf("existing source overwritten: %q", data)
	}
}

func TestInvalidNames(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"1project", "bad;name", "bad\nname", "-argument", "name space"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			parent := t.TempDir()
			directory := filepath.Join(parent, name)
			if err := Run(t.Context(), []string{"new", directory}, io.Discard, io.Discard); err == nil {
				t.Fatal("accepted unsafe project name")
			}
			entries, err := os.ReadDir(parent)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Fatalf("invalid project name created files: %v", entries)
			}
		})
	}
}

func TestCachePreservesPaths(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "CMakeCache.txt")
	cache := "CMAKE_CXX_COMPILER:FILEPATH=C:/Program Files/compiler/bin/cl.exe\nCMAKE_PREFIX_PATH:STRING=/a path;/another\nCMAKE_TOOLCHAIN_FILE:FILEPATH=/tool chain/vcpkg.cmake\nVCPKG_INSTALLED_DIR:PATH=/deps\nOPENSSL_ROOT_DIR:PATH=OPENSSL_ROOT_DIR-NOTFOUND\nBUILD_TESTING:BOOL=ON\nIGNORED:STRING=secret\n"
	if err := os.WriteFile(path, []byte(cache), 0o644); err != nil {
		t.Fatal(err)
	}
	config, err := readCache(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"-DCMAKE_CXX_COMPILER=C:/Program Files/compiler/bin/cl.exe", "-DCMAKE_PREFIX_PATH=/a path;/another", "-DCMAKE_TOOLCHAIN_FILE=/tool chain/vcpkg.cmake", "-DVCPKG_INSTALLED_DIR=/deps"}
	if strings.Join(config.CMakeArgs, "\n") != strings.Join(want, "\n") {
		t.Fatalf("cache arguments = %q, want %q", config.CMakeArgs, want)
	}
}

func TestStageSDKLeavesPublishedMetadataIntact(t *testing.T) {
	t.Parallel()
	prefix := t.TempDir()
	published, err := stageSDK(prefix, sdk{Format: 1, Configuration: "Release"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(published, metadataPath(prefix)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(metadataPath(prefix), 0o600); err != nil {
		t.Fatal(err)
	}
	staged, err := stageSDK(prefix, sdk{Format: 1, Configuration: "Debug"})
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(staged)
	if filepath.Dir(staged) != filepath.Dir(metadataPath(prefix)) {
		t.Fatalf("staged SDK metadata is outside the publication directory: %s", staged)
	}
	config, err := loadSDK(prefix)
	if err != nil || config.Configuration != "Release" {
		t.Fatalf("before publication, got configuration %q and error %v", config.Configuration, err)
	}
	if err := os.Rename(staged, metadataPath(prefix)); err != nil {
		t.Fatal(err)
	}
	config, err = loadSDK(prefix)
	if err != nil || config.Configuration != "Debug" {
		t.Fatalf("after publication, got configuration %q and error %v", config.Configuration, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(metadataPath(prefix))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("published SDK metadata mode = %o, want 600", info.Mode().Perm())
		}
	}
}

func TestExplicitPathsWithoutHomeDirectory(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	t.Setenv("CONNECTCPP_ROOT", "")
	for _, args := range [][]string{
		{"setup", "--help"}, {"build", "--help"}, {"doctor", "--help"},
		{"skill", "install", "--help"},
	} {
		if err := Run(t.Context(), args, io.Discard, io.Discard); err != nil {
			t.Errorf("Run(%q): %v", args, err)
		}
	}
	prefix := t.TempDir()
	for _, args := range [][]string{
		{"setup", "--prefix", prefix, "--source", t.TempDir()},
		{"build", "--prefix", prefix}, {"doctor", "--prefix", prefix},
	} {
		if err := Run(t.Context(), args, io.Discard, io.Discard); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Run(%q): got %v, want missing source or SDK file", args, err)
		}
	}
	dir := filepath.Join(prefix, "skill")
	if err := Run(t.Context(), []string{"skill", "install", "--dir", dir}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
}

func TestErrorsAndHelp(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name      string
		args      []string
		wantError bool
	}{
		{name: "help", args: []string{"--help"}},
		{name: "setup help", args: []string{"setup", "--help"}},
		{name: "new help", args: []string{"new", "--help"}},
		{name: "unknown", args: []string{"typo"}, wantError: true},
		{name: "missing directory", args: []string{"new"}, wantError: true},
		{name: "missing SDK", args: []string{"build", "--prefix", t.TempDir()}, wantError: true},
		{name: "wrong source", args: []string{"setup", "--source", t.TempDir()}, wantError: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var output bytes.Buffer
			err := Run(t.Context(), tt.args, &output, &output)
			if (err != nil) != tt.wantError {
				t.Fatalf("Run(%q) = %v, wantError %v", tt.args, err, tt.wantError)
			}
		})
	}
}

func TestCommandFailure(t *testing.T) {
	t.Parallel()
	// CMake -E false works on every supported platform; errors must propagate.
	if err := run(t.Context(), io.Discard, io.Discard, "cmake", "--version"); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), io.Discard, io.Discard, "cmake", "-E", "false"); err == nil {
		t.Fatal("discarded child command failure")
	}
}
