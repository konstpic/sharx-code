package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/konstpic/sharx-code/v2/config"
	"github.com/konstpic/sharx-code/v2/util/sys"
	"github.com/shirou/gopsutil/v4/mem"
)

// The executable and its digest are fixed by SharX. An operator-supplied URL can only supply GGUF data.
const assistantRuntimeURL = "https://github.com/mozilla-ai/llamafile/releases/download/0.10.6/llamafile-0.10.6-thin"
const assistantRuntimeSHA = "756bf97febae557084e8ced9bde7a1cb0c7f6ce778530d582afa219406237a50"

type assistantDownload struct {
	State   string `json:"state"`
	File    string `json:"file,omitempty"`
	Bytes   int64  `json:"bytes,omitempty"`
	Size    int64  `json:"size,omitempty"`
	Message string `json:"message,omitempty"`
	Digest  string `json:"digest,omitempty"`
}
type assistantLocal struct {
	mu         sync.Mutex
	cancel     context.CancelFunc
	generation int
	progress   assistantDownload
}

func validAssistantDigest(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == sha256.Size
}
func assistantModelCacheID(source, digest string) string {
	if digest != "" {
		return digest
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte("GGUF URL:"+source)))
}
func (c storedAssistantProvider) modelCacheID() string {
	return assistantModelCacheID(c.ModelURL, c.SHA)
}
func assistantDir() string {
	dir, _ := filepath.Abs(filepath.Join(config.GetDataFolderPath(), "assistant"))
	return dir
}
func assistantAsset(digest string) string { return filepath.Join(assistantDir(), digest) }
func hasAssistantAsset(digest string) bool {
	if !validAssistantDigest(digest) {
		return false
	}
	f, e := os.Stat(assistantAsset(digest))
	return e == nil && f.Mode().IsRegular() && f.Size() > 0
}
func (l *assistantLocal) status(c storedAssistantProvider) assistantDownload {
	l.mu.Lock()
	defer l.mu.Unlock()
	if hasAssistantAsset(c.modelCacheID()) && hasAssistantAsset(assistantRuntimeSHA) {
		v := assistantDownload{State: "ready", Digest: c.SHA}
		if c.SHA == "" {
			b, _ := os.ReadFile(assistantAsset(c.modelCacheID()) + ".sha256")
			if validAssistantDigest(string(b)) {
				v.Digest = string(b)
			}
		}
		return v
	}
	if l.progress.State != "" && l.progress.State != "ready" {
		return l.progress
	}
	return assistantDownload{State: "new"}
}
func (l *assistantLocal) stop() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.generation++
	if l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
	l.progress = assistantDownload{}
}
func (l *assistantLocal) prepare(c storedAssistantProvider) {
	if hasAssistantAsset(c.modelCacheID()) && hasAssistantAsset(assistantRuntimeSHA) {
		return
	}
	l.mu.Lock()
	if l.cancel != nil {
		l.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	l.generation++
	gen := l.generation
	l.cancel = cancel
	l.progress = assistantDownload{State: "downloading"}
	l.mu.Unlock()
	go func() {
		defer cancel()
		update := func(v assistantDownload) {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.generation == gen {
				l.progress = v
			}
		}
		err := os.MkdirAll(assistantDir(), 0700)
		assets := []struct {
			name, url, sha string
			max            int64
		}{{"runtime", assistantRuntimeURL, assistantRuntimeSHA, 64 << 20}, {"GGUF", c.ModelURL, c.SHA, 16 << 30}}
		for _, asset := range assets {
			if err != nil {
				break
			}
			if hasAssistantAsset(assistantModelCacheID(asset.url, asset.sha)) {
				continue
			}
			err = fetchAssistantAsset(ctx, asset.url, asset.sha, asset.max, asset.name == "GGUF", func(n, total int64) {
				update(assistantDownload{State: "downloading", File: asset.name, Bytes: n, Size: total})
			})
		}
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.generation != gen {
			return
		}
		l.cancel = nil
		if err != nil {
			l.progress = assistantDownload{State: "error", Message: err.Error()}
		} else {
			l.progress = assistantDownload{State: "ready"}
		}
	}()
}

func fetchAssistantAsset(ctx context.Context, source, digest string, max int64, model bool, progress func(int64, int64)) error {
	if !(model && digest == "") && !validAssistantDigest(digest) {
		return errors.New("Invalid asset digest")
	}
	client := http.Client{CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != "https" || len(via) > 8 {
			return errors.New("Unsafe download redirect")
		}
		return nil
	}}
	req, err := http.NewRequestWithContext(ctx, "GET", source, nil)
	if err != nil {
		return errors.New("Invalid download URL")
	}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("Could not reach the download server")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("Download returned HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > max {
		return errors.New("Download exceeds the allowed size")
	}
	f, err := os.CreateTemp(assistantDir(), ".download-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	h := sha256.New()
	w := io.MultiWriter(f, h)
	buf := make([]byte, 128<<10)
	var n int64
	progress(0, resp.ContentLength)
	for {
		nr, readErr := resp.Body.Read(buf)
		if nr > 0 {
			n += int64(nr)
			if n > max {
				return errors.New("Download exceeds the allowed size")
			}
			if _, err = w.Write(buf[:nr]); err != nil {
				return err
			}
			progress(n, resp.ContentLength)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return errors.New("Download interrupted")
		}
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if digest != "" && actual != digest {
		return errors.New("Downloaded file does not match its SHA-256")
	}
	if model {
		var magic [4]byte
		if _, err = f.ReadAt(magic[:], 0); err != nil || string(magic[:]) != "GGUF" {
			return errors.New("Downloaded model is not GGUF")
		}
	} else if err = f.Chmod(0700); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	path := assistantAsset(assistantModelCacheID(source, digest))
	if model && digest == "" {
		if err = os.WriteFile(path+".sha256", []byte(actual), 0600); err != nil {
			return err
		}
	}
	return os.Rename(f.Name(), path)
}

// One local inference process per request. Closing the request releases model memory immediately.
func (l *assistantLocal) start(ctx context.Context, c storedAssistantProvider) (assistantEndpoint, func(), error) {
	empty := assistantEndpoint{}
	noop := func() {}
	if !hasAssistantAsset(c.modelCacheID()) || !hasAssistantAsset(assistantRuntimeSHA) {
		return empty, noop, errors.New("Local model is not ready. Enable the assistant and check download progress in General settings")
	}
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return empty, noop, errors.New("Local inference requires Linux or macOS")
	}
	modelFile, err := os.Stat(assistantAsset(c.modelCacheID()))
	if err != nil {
		return empty, noop, err
	}
	// The quantized weights, KV cache and context must fit alongside the panel.
	required := uint64(modelFile.Size()) + (512 << 20)
	if memory, e := mem.VirtualMemory(); e == nil && memory.Available < required {
		return empty, noop, fmt.Errorf("Local model needs approximately %.1f GiB of available RAM. Select a smaller GGUF or external API", float64(required)/(1<<30))
	}
	if group := sys.GetContainerStats(); group != nil && group.MemoryLimit > 0 && group.MemoryLimit < required {
		return empty, noop, errors.New("Container memory limit is too low for these weights")
	}
	socket, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return empty, noop, err
	}
	addr := socket.Addr().String()
	port := strconv.Itoa(socket.Addr().(*net.TCPAddr).Port)
	socket.Close()
	scratch, err := os.MkdirTemp(assistantDir(), ".session-*")
	if err != nil {
		return empty, noop, err
	}
	remove := func() { os.RemoveAll(scratch) }
	key := uuid.NewString()
	keyfile := filepath.Join(scratch, "api-key")
	if err = os.WriteFile(keyfile, []byte(key+"\n"), 0600); err != nil {
		remove()
		return empty, noop, err
	}
	// APE has a POSIX shell bootstrap on Linux systems without binfmt_misc. All arguments are fixed or generated internally.
	run, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(run, "nice", "-n", "10", "/bin/sh", assistantAsset(assistantRuntimeSHA), "--server", "--gpu", "disable", "--no-warmup", "--host", "127.0.0.1", "--port", port, "-m", assistantAsset(c.modelCacheID()), "--alias", "sharx-local", "--api-key-file", keyfile, "-c", "4096", "-t", "2", "-tb", "2", "-np", "1", "--chat-template-kwargs", `{"enable_thinking":false}`, "--reasoning-budget", "0")
	cmd.Dir = scratch
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + scratch, "TMPDIR=" + scratch}
	if err = cmd.Start(); err != nil {
		cancel()
		remove()
		return empty, noop, errors.New("Could not start the local model runtime")
	}
	finished := make(chan struct{})
	go func() { _ = cmd.Wait(); close(finished) }()
	close := func() { cancel(); <-finished; remove() }
	endpoint := assistantEndpoint{"http://" + addr + "/v1", "sharx-local", key}
	client := http.Client{Timeout: time.Second}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			close()
			return empty, noop, errors.New("Local model startup timed out")
		case <-finished:
			close()
			return empty, noop, errors.New("Local runtime exited. Check available RAM and model compatibility")
		case <-tick.C:
			req, _ := http.NewRequestWithContext(ctx, "GET", "http://"+addr+"/health", nil)
			req.Header.Set("Authorization", "Bearer "+key)
			r, e := client.Do(req)
			if e == nil {
				r.Body.Close()
				if r.StatusCode == 200 {
					return endpoint, close, nil
				}
			}
		}
	}
}
