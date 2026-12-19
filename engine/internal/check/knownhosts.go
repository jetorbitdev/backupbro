package check

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

var knownHostsMu sync.Mutex

// userError carries a message meant for the user through the SSH handshake,
// which wraps host key callback errors.
type userError struct{ msg string }

func (e *userError) Error() string { return e.msg }

func hostKeyChanged(addr, path string) error {
	return &userError{fmt.Sprintf(
		"Kunci host SSH %s berubah (kemungkinan serangan man-in-the-middle). Hapus baris host ini dari %s jika memang servernya diganti.",
		knownhosts.Normalize(addr), path)}
}

// tofu returns a trust-on-first-use host key callback backed by an OpenSSH
// known_hosts file, plus the host key algorithms to negotiate. Unknown hosts
// are appended; a changed key is rejected.
func tofu(path, addr string) (ssh.HostKeyCallback, []string, error) {
	known, err := knownKeys(path, addr)
	if err != nil {
		return nil, nil, err
	}
	cb := func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		knownHostsMu.Lock()
		defer knownHostsMu.Unlock()

		db, err := knownhosts.New(path)
		if errors.Is(err, os.ErrNotExist) {
			return appendKnownHost(path, hostname, key)
		}
		if err != nil {
			return &userError{fmt.Sprintf("File %s tidak bisa dibaca: %v", path, err)}
		}
		err = db(hostname, remote, key)
		var keyErr *knownhosts.KeyError
		switch {
		case err == nil:
			return nil
		case errors.As(err, &keyErr) && len(keyErr.Want) == 0:
			return appendKnownHost(path, hostname, key)
		case errors.As(err, &keyErr):
			return hostKeyChanged(hostname, path)
		}
		return &userError{fmt.Sprintf("Kunci host SSH %s ditolak: %v", knownhosts.Normalize(hostname), err)}
	}
	return cb, hostKeyAlgorithms(known), nil
}

// knownKeys lists the keys recorded for addr. knownhosts has no lookup API,
// but checking a key that cannot match makes it report the recorded ones.
func knownKeys(path, addr string) ([]knownhosts.KnownKey, error) {
	knownHostsMu.Lock()
	defer knownHostsMu.Unlock()

	db, err := knownhosts.New(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("File %s tidak bisa dibaca: %v", path, err)
	}
	probe, err := ssh.NewPublicKey(ed25519.PublicKey(make([]byte, ed25519.PublicKeySize)))
	if err != nil {
		return nil, err
	}
	var keyErr *knownhosts.KeyError
	if err := db(addr, &net.TCPAddr{}, probe); errors.As(err, &keyErr) {
		return keyErr.Want, nil
	}
	return nil, nil
}

// hostKeyAlgorithms restricts negotiation to the key types already on file.
// Without it the server may offer a different key type than the one
// recorded (e.g. by OpenSSH), which would look like a changed key.
func hostKeyAlgorithms(known []knownhosts.KnownKey) []string {
	var algos []string
	seen := map[string]bool{}
	add := func(a string) {
		if !seen[a] {
			seen[a] = true
			algos = append(algos, a)
		}
	}
	for _, k := range known {
		if t := k.Key.Type(); t == ssh.KeyAlgoRSA {
			add(ssh.KeyAlgoRSASHA512)
			add(ssh.KeyAlgoRSASHA256)
			add(ssh.KeyAlgoRSA)
		} else {
			add(t)
		}
	}
	return algos
}

func appendKnownHost(path, hostname string, key ssh.PublicKey) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return &userError{fmt.Sprintf("Folder untuk %s tidak bisa dibuat: %s", path, fsReason(err))}
	}
	line := knownhosts.Line([]string{knownhosts.Normalize(hostname)}, key) + "\n"
	if !endsWithNewline(path) {
		line = "\n" + line
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return &userError{fmt.Sprintf("File %s tidak bisa ditulis: %s", path, fsReason(err))}
	}
	_, err = f.WriteString(line)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return &userError{fmt.Sprintf("File %s tidak bisa ditulis: %s", path, fsReason(err))}
	}
	return nil
}

// endsWithNewline reports whether the file is missing, empty or ends in "\n".
func endsWithNewline(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return true
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() == 0 {
		return true
	}
	b := make([]byte, 1)
	if _, err := f.ReadAt(b, st.Size()-1); err != nil && err != io.EOF {
		return true
	}
	return b[0] == '\n'
}
