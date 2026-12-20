package common

import (
	"crypto/rand"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"strings"

	"codeberg.org/sdassow/atomic"
	"github.com/go-http-utils/headers"
)

var (
	// current OS username
	User = (func() string {
		u, err := user.Current()
		if err != nil {
			return "root"
		}
		if os.PathSeparator == '\\' {
			// on Windows it's "WORKSTATION\username" format
			if _, user, found := strings.Cut(u.Username, string(os.PathSeparator)); found {
				return user
			}
		}
		return u.Username
	})()

	IsApp = false // whether running as windows desktop app
)

// Works similar to shell's expansion.
// Expand "~/" to home dir;
// Expand "$VAR" or "${VAR}" to environment variables
func ExpandPath(fspath string) string {
	// 1. Handle home directory expansion (~ or ~/)
	if fspath == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			fspath = home
		}
	} else if strings.HasPrefix(fspath, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			// fspath[1:] keeps the "/" from "~/", resulting in home + "/path"
			fspath = home + fspath[1:]
		}
	}

	// 2. Handle environment variable expansion ($VAR or ${VAR})
	return os.ExpandEnv(fspath)
}

// Atomically writes data to a file with 0600 permission.
// It uses a temporary file, fsync, and atomic rename to ensure that the file is either fully written or not written at all.
// This prevents data corruption or loss in case of an interruption or out-of-disk-space error during the write operation.
func AtomicWriteFile(path string, writeContent func(writer io.Writer) error) error {
	return AtomicWriteFileWithMode(path, 0600, writeContent)
}

// AtomicWriteFileWithMode atomically writes data to path with the given file mode.
// If mode is 0, it preserves the existing file's mode or defaults to 0644 for new files.
func AtomicWriteFileWithMode(path string, mode os.FileMode, writeContent func(writer io.Writer) error) error {
	dir, file := filepath.Split(path)
	if dir == "" {
		dir = "."
	}

	f, err := os.CreateTemp(dir, "."+file+".tmp-*")
	if err != nil {
		return fmt.Errorf("cannot create temp file: %w", err)
	}
	tmpName := f.Name()
	committed := false
	closed := false
	defer func() {
		if !closed {
			_ = f.Close()
		}
		if !committed {
			_ = os.Remove(tmpName)
		}
	}()

	if err := writeContent(f); err != nil {
		return fmt.Errorf("cannot write data to tempfile %q: %w", tmpName, err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("cannot flush tempfile %q: %w", tmpName, err)
	}
	srcInfo, err := f.Stat()
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("cannot close tempfile %q: %w", tmpName, err)
	}
	closed = true

	targetMode := mode
	if targetMode == 0 {
		if destInfo, statErr := os.Stat(path); statErr == nil {
			targetMode = destInfo.Mode().Perm()
		} else if os.IsNotExist(statErr) {
			targetMode = 0644
		} else {
			return statErr
		}
	}
	if targetMode != 0 && targetMode != srcInfo.Mode().Perm() {
		if err := os.Chmod(tmpName, targetMode); err != nil {
			return fmt.Errorf("cannot set filemode on tempfile %q: %w", tmpName, err)
		}
	}

	if err := atomic.ReplaceFile(tmpName, path); err != nil {
		return fmt.Errorf("cannot replace %q with tempfile %q: %w", path, tmpName, err)
	}
	committed = true
	return nil
}

func AtomicWriteFileContents(path string, data []byte) error {
	return AtomicWriteFile(path, func(writer io.Writer) error {
		_, err := writer.Write(data)
		return err
	})
}

func IsSameOrigin(r *http.Request) bool {
	origin := r.Header.Get(headers.Origin)
	return origin == "" || strings.HasSuffix(origin, "://"+r.Host)
}

func ReadStdinLine() string {
	var line string
	_, err := fmt.Scanln(&line)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(line)
}

// Check if path exists and is file (not dir)
func FileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// Return a cryptographically secure random string of format /[a-zA-Z0-9]{length}/ .
// If digigOnly is true, return  /[0-9]{length}/
func RandString(length int, digitOnly bool) string {
	if length <= 0 {
		return ""
	}
	var rand_chars = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	if digitOnly {
		rand_chars = "0123456789"
	}
	var sb strings.Builder
	// (math.MaxUint8 / len(rand_chars)) results in an integer, e.g., 4
	// The result is directly cast to float64, e.g., 4.0
	// This is multiplied by float64(len(rand_chars))
	var max byte = byte(float64(math.MaxUint8/len(rand_chars)) * float64(len(rand_chars)))
	buf := make([]byte, length)
outer:
	for {
		if _, err := rand.Read(buf); err != nil {
			panic("rand.Read() failed")
		}
		for _, byte := range buf {
			// By taking only the numbers up to a multiple of char space size and discarding others,
			// we expect a uniform distribution of all possible chars.
			if byte < max {
				sb.WriteByte(rand_chars[int(byte)%len(rand_chars)])
			}
			if sb.Len() >= length {
				break outer
			}
		}
	}
	return sb.String()
}

func LookupEnv(env []string, key string) string {
	prefix := key + "="
	for _, e := range env {
		if value, ok := strings.CutPrefix(e, prefix); ok {
			return value
		} else if e == key {
			return ""
		}
	}
	return ""
}
