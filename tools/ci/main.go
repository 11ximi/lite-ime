// Command ci runs the Lite IME release metadata, model, TSF, packaging and
// artifact collection steps on top of github.com/11ximi/lite-kit/packaging.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/11ximi/lite-ime/internal/setup"
	"github.com/11ximi/lite-kit/packaging"
)

const (
	modelFileName     = setup.ModelFileName
	modelCheckPath    = "data/" + modelFileName + ".sha256"
	modelDefaultURL   = "https://github.com/11ximi/lite-ime/releases/download/model-v10/" + modelFileName
	pinyinCheckPath   = "data/pinyin-testdata.sha256"
	pinyinDataURLBase = "https://raw.githubusercontent.com/mozillazg/pinyin-data/v0.16.2/"
	phraseDataURLBase = "https://raw.githubusercontent.com/mozillazg/phrase-pinyin-data/v0.20.1/"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Println("Usage: go run ./tools/ci version | notes [version] | fetch-model | build windows/amd64 [mygo-build-flags...] | installer <build-dir> <goarch> | collect <os/arch>")
		return nil
	}
	root, err := packaging.FindRepoRoot()
	if err != nil {
		return err
	}
	cfg, err := packaging.LoadMetadata(root, os.Getenv, packaging.MetadataOptions{RequireChangelog: true})
	if err != nil {
		return err
	}
	switch args[0] {
	case "version":
		if len(args) != 1 {
			return errors.New("version takes no arguments")
		}
		fmt.Println(cfg.Version)
		return nil
	case "notes":
		ver := cfg.Version
		if len(args) == 2 {
			ver = strings.TrimPrefix(args[1], "v")
		} else if len(args) > 2 {
			return errors.New("notes takes at most one version argument")
		}
		notes, err := packaging.ReleaseNotes(filepath.Join(root, "CHANGELOG.md"), ver)
		if err != nil {
			return err
		}
		fmt.Print(notes)
		return nil
	case "fetch-model":
		if len(args) != 1 {
			return errors.New("fetch-model takes no arguments")
		}
		path, err := ensureModel(root)
		if err != nil {
			return err
		}
		if err := ensurePinyinData(root); err != nil {
			return err
		}
		fmt.Println(path)
		return nil
	case "package", "build":
		if len(args) < 2 {
			return fmt.Errorf("usage: go run ./tools/ci %s windows/amd64 [mygo-build-flags...]", args[0])
		}
		if args[1] != "windows/amd64" {
			return fmt.Errorf("lite-ime release targets are windows/amd64 only, got %q", args[1])
		}
		return buildWindows(context.Background(), root, cfg, args[2:])
	case "installer":
		if len(args) != 3 {
			return errors.New("usage: go run ./tools/ci installer <build-dir> <goarch>")
		}
		out, err := packaging.BuildWindowsInstaller(context.Background(), cfg, args[1], args[2])
		if err != nil {
			return err
		}
		fmt.Println(out)
		return nil
	case "collect":
		if len(args) != 2 {
			return errors.New("usage: go run ./tools/ci collect <os/arch>")
		}
		names, err := packaging.Collect(root, cfg, args[1])
		if err != nil {
			return err
		}
		for _, n := range names {
			fmt.Println(n)
		}
		return nil
	default:
		return fmt.Errorf("unknown subcommand %q", args[0])
	}
}

func ensureModel(root string) (string, error) {
	path := filepath.Join(root, "data", modelFileName)
	want, err := checksumFor(root, modelCheckPath, modelFileName)
	if err != nil {
		return "", err
	}
	if err := verifyOrFetch(path, want, func() string {
		url := strings.TrimSpace(os.Getenv("LITE_IME_MODEL_URL"))
		if url == "" {
			url = modelDefaultURL
		}
		return url
	}, 256<<20); err != nil {
		return "", err
	}
	return path, nil
}

func ensurePinyinData(root string) error {
	for _, item := range []struct {
		name string
		url  string
	}{
		{"pinyin.txt", pinyinDataURLBase + "pinyin.txt"},
		{"large_pinyin.txt", phraseDataURLBase + "large_pinyin.txt"},
	} {
		want, err := checksumFor(root, pinyinCheckPath, item.name)
		if err != nil {
			return err
		}
		path := filepath.Join(root, "data", "raw", item.name)
		if err := verifyOrFetch(path, want, func() string { return item.url }, 64<<20); err != nil {
			return err
		}
	}
	return nil
}

func checksumFor(root, checkPath, name string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, checkPath))
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(data)) {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if fields[1] != name && fields[1] != "*"+name {
			continue
		}
		if len(fields[0]) != 64 {
			return "", fmt.Errorf("invalid checksum for %s in %s", name, checkPath)
		}
		if _, err := hex.DecodeString(fields[0]); err != nil {
			return "", fmt.Errorf("invalid checksum for %s in %s: %w", name, checkPath, err)
		}
		return fields[0], nil
	}
	return "", fmt.Errorf("checksum for %s not found in %s", name, checkPath)
}

func verifyOrFetch(path, want string, urlFn func() string, maxBytes int64) error {
	if info, err := os.Stat(path); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("path is not a regular file: %s", path)
		}
		got, err := fileSHA256(path)
		if err != nil {
			return err
		}
		if !strings.EqualFold(got, want) {
			return fmt.Errorf("checksum mismatch for %s: got %s, want %s", path, got, want)
		}
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	url := urlFn()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "lite-ime-ci")
	if token := strings.TrimSpace(firstNonEmpty(os.Getenv("GITHUB_TOKEN"), os.Getenv("GH_TOKEN"))); token != "" {
		if strings.Contains(url, "github.com") {
			req.Header.Set("Authorization", "Bearer "+token)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("download %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", url, resp.Status)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	h := sha256.New()
	written, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		_ = tmp.Close()
		return err
	}
	if written > maxBytes {
		_ = tmp.Close()
		return fmt.Errorf("download %s exceeds %d bytes", url, maxBytes)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, want) {
		return fmt.Errorf("downloaded checksum mismatch for %s from %s: got %s, want %s", path, url, got, want)
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func buildWindows(ctx context.Context, root string, cfg packaging.Config, extra []string) error {
	modelPath, err := ensureModel(root)
	if err != nil {
		return err
	}
	resourcesDir := filepath.Join(root, "resources", "windows-amd64")
	if err := os.RemoveAll(resourcesDir); err != nil {
		return err
	}
	if err := os.MkdirAll(resourcesDir, 0o755); err != nil {
		return err
	}
	defer func() {
		_ = os.RemoveAll(resourcesDir)
		_ = os.Remove(filepath.Join(root, "resources"))
	}()
	if err := copyFile(modelPath, filepath.Join(resourcesDir, modelFileName)); err != nil {
		return err
	}
	if err := buildTSF(root, resourcesDir); err != nil {
		return err
	}

	outBase := filepath.Join(root, cfg.OutDir())
	buildArgs := packaging.MyGoBuildArgs(outBase, "windows/amd64", extra)
	env := withEnv(os.Environ(), map[string]string{
		"CGO_ENABLED": "0",
		"GOOS":        "",
		"GOARCH":      "",
	})
	if goflags := strings.TrimSpace(os.Getenv("GOFLAGS")); !strings.Contains(goflags, "-gcflags=") {
		env = withEnv(env, map[string]string{"GOFLAGS": strings.TrimSpace(goflags + " -gcflags=all=-l")})
	}
	if strings.TrimSpace(os.Getenv("MYGO_UPDATER_PRIVATE_KEY")) == "" {
		if keyPath := strings.TrimSpace(os.Getenv("MYGO_UPDATER_PRIVATE_KEY_FILE")); keyPath != "" {
			key, err := os.ReadFile(keyPath)
			if err != nil {
				return fmt.Errorf("reading MYGO_UPDATER_PRIVATE_KEY_FILE: %w", err)
			}
			env = withEnv(env, map[string]string{"MYGO_UPDATER_PRIVATE_KEY": strings.TrimSpace(string(key))})
		}
	}
	if err := runCmd(ctx, root, env, "go", buildArgs...); err != nil {
		return err
	}
	buildDir := filepath.Join(outBase, "windows-amd64")
	installer, err := packaging.BuildWindowsInstaller(ctx, cfg, buildDir, "amd64")
	if err != nil {
		return err
	}
	fmt.Println(installer)
	names, err := packaging.Collect(root, cfg, "windows/amd64")
	if err != nil {
		return err
	}
	for _, name := range names {
		fmt.Println(filepath.Join(outBase, "release", name))
	}
	return nil
}

func buildTSF(root, outDir string) error {
	cxx64, err := findTool("MINGW_CXX64", "x86_64-w64-mingw32-clang++", "x86_64-w64-mingw32-g++", filepath.Join(homeDir(), ".local", "opt", "llvm-mingw", "bin", "x86_64-w64-mingw32-clang++"))
	if err != nil {
		return err
	}
	cxx32, err := findTool("MINGW_CXX32", "i686-w64-mingw32-clang++", "i686-w64-mingw32-g++", filepath.Join(homeDir(), ".local", "opt", "llvm-mingw", "bin", "i686-w64-mingw32-clang++"))
	if err != nil {
		return err
	}
	rc64, err := findTool("MINGW_RC64", "x86_64-w64-mingw32-windres", filepath.Join(homeDir(), ".local", "opt", "llvm-mingw", "bin", "x86_64-w64-mingw32-windres"))
	if err != nil {
		return err
	}
	rc32, err := findTool("MINGW_RC32", "i686-w64-mingw32-windres", filepath.Join(homeDir(), ".local", "opt", "llvm-mingw", "bin", "i686-w64-mingw32-windres"))
	if err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "lite-ime-tsf-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	sources := []string{
		"tsf/dllmain.cpp", "tsf/tsf_tip.cpp", "tsf/ipc_client.cpp",
		"tsf/inproc_popup.cpp", "tsf/candidate_list.cpp",
	}
	flags := []string{
		"-std=c++17", "-O2", "-s", "-shared", "-static", "-DUNICODE", "-D_UNICODE",
		"-DWIN32_LEAN_AND_MEAN", "-Wall", "-Wextra", "-Wno-unused-parameter",
	}
	libs := []string{"-lole32", "-loleaut32", "-luuid", "-ladvapi32", "-luser32", "-lgdi32"}
	for _, item := range []struct {
		rc, cxx, out string
	}{
		{rc64, cxx64, filepath.Join(outDir, "LiteImeTSF64.dll")},
		{rc32, cxx32, filepath.Join(outDir, "LiteImeTSF32.dll")},
	} {
		obj := filepath.Join(work, filepath.Base(item.out)+".res.o")
		if err := runCmd(context.Background(), root, nil, item.rc, "tsf/resource.rc", "-O", "coff", "-o", obj); err != nil {
			return err
		}
		args := append([]string{}, flags...)
		args = append(args, sources...)
		args = append(args, obj, "tsf/LiteImeTSF.def", "-o", item.out)
		args = append(args, libs...)
		if err := runCmd(context.Background(), root, nil, item.cxx, args...); err != nil {
			return err
		}
	}
	return nil
}

func findTool(envName string, candidates ...string) (string, error) {
	if v := strings.TrimSpace(os.Getenv(envName)); v != "" {
		info, err := os.Stat(v)
		if err != nil || info.IsDir() {
			return "", fmt.Errorf("%s=%q is not an executable file", envName, v)
		}
		return v, nil
	}
	for _, c := range candidates {
		if p, err := exec.LookPath(c); err == nil {
			return p, nil
		}
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c, nil
		}
	}
	return "", fmt.Errorf("required toolchain not found: set %s or install one of %v", envName, candidates)
}

func runCmd(ctx context.Context, dir string, env []string, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %v: %w", name, args, err)
	}
	return nil
}

func withEnv(base []string, changes map[string]string) []string {
	out := make([]string, 0, len(base)+len(changes))
	for _, item := range base {
		k, _, _ := strings.Cut(item, "=")
		if _, ok := changes[k]; !ok {
			out = append(out, item)
		}
	}
	for k, v := range changes {
		if v != "" {
			out = append(out, k+"="+v)
		}
	}
	return out
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func homeDir() string {
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	if runtime.GOOS == "windows" {
		return os.Getenv("USERPROFILE")
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
