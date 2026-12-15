package secretfile

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"pgregory.net/rapid"
)

type keychain struct {
	secrets       map[string][]byte
	err           error
	entered, open chan struct{}
}

func (k *keychain) Get(key string) ([]byte, error) {
	if k.entered != nil {
		close(k.entered)
		k.entered = nil
		<-k.open
	}
	if k.err != nil {
		return nil, k.err
	}
	if v, ok := k.secrets[key]; ok {
		return v, nil
	}
	return nil, mygo.ErrSecretNotFound
}

func (k *keychain) Set(key string, value []byte) error {
	k.secrets[key] = value
	return nil
}

func TestAnUnencryptedCredentialIsEncryptedInPlace(t *testing.T) {
	path, ctx := filepath.Join(t.TempDir(), "cookie.txt"), context.Background()
	rapid.Check(t, func(t *rapid.T) {
		value := rapid.StringOfN(rapid.RuneFrom([]rune("abcXYZ019;=_-")), 8, 120, -1).Draw(t, "value")
		_ = os.WriteFile(path, []byte("  "+value+"\n"), 0o600)
		f := &File{Path: path, Keychain: &keychain{secrets: map[string][]byte{}}, Name: "cookie"}
		for range 2 {
			if got, err := f.Load(ctx); err != nil || got != value {
				t.Fatalf("Load = %q, %v; want %q", got, err, value)
			}
		}
		if data, err := os.ReadFile(path); err != nil || !bytes.HasPrefix(data, sealed) || bytes.Contains(data, []byte(value)) {
			t.Fatalf("file is not encrypted: %q, %v", data, err)
		}
		if _, missingErr := (&File{Path: path, Keychain: &keychain{}, Name: "cookie"}).Load(ctx); missingErr == nil || errors.Is(missingErr, ErrNotSaved) {
			t.Fatalf("missing key: Load = %v; want an encryption error", missingErr)
		}
	})
}

func TestARefusingStoreNeverLosesTheCredential(t *testing.T) {
	path, ctx := filepath.Join(t.TempDir(), "cookie.txt"), context.Background()
	rapid.Check(t, func(t *rapid.T) {
		value := rapid.StringOfN(rapid.RuneFrom([]rune("abcXYZ019;=_-")), 8, 80, -1).Draw(t, "value")
		_ = os.WriteFile(path, []byte(value), 0o600)
		k := &keychain{secrets: map[string][]byte{}, err: errors.New("the keyring is locked")}
		f := &File{Path: path, Keychain: k, Name: "cookie"}
		got, loadErr := f.Load(ctx)
		saveErr := f.Save(ctx, value+"new")
		if data, _ := os.ReadFile(path); loadErr != nil || got != value || saveErr == nil || string(data) != value {
			t.Fatalf("Load = %q, %v; Save = %v; file = %q", got, loadErr, saveErr, data)
		}
		k.err = nil
		got, err := f.Load(ctx)
		if data, _ := os.ReadFile(path); err != nil || got != value || !bytes.HasPrefix(data, sealed) {
			t.Fatalf("after unlocking, Load = %q, %v, file = %q", got, err, data)
		}
	})
}

func TestCredentialOperationsAgainstFakeStore(t *testing.T) {
	dir, ctx := t.TempDir(), context.Background()
	rapid.Check(t, func(t *rapid.T) {
		var store Keychain = &keychain{secrets: map[string][]byte{}}
		if rapid.Bool().Draw(t, "no-store") {
			store = NoKeychain{}
		}
		_, noStore := store.(NoKeychain)
		files := []*File{{Path: filepath.Join(dir, "nested", "cookie.txt"), Keychain: store, Name: "credentials"}, {Path: filepath.Join(dir, "lastfm.txt"), Keychain: store, Name: "credentials"}}
		_ = os.RemoveAll(dir)
		model := map[int]string{}
		pick := func(t *rapid.T) int { return rapid.IntRange(0, 1).Draw(t, "which") }
		t.Repeat(map[string]func(*rapid.T){
			"": func(t *rapid.T) {
				for i, f := range files {
					got, err := f.Load(ctx)
					want, ok := model[i]
					if ok != (err == nil) || ok && got != want || !ok && !errors.Is(err, ErrNotSaved) {
						t.Fatalf("credential %d: Load = %q, %v; want %q, %t", i, got, err, want, ok)
					}
					data, readErr := os.ReadFile(f.Path)
					info, statErr := os.Stat(f.Path)
					if ok && (readErr != nil || statErr != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 || !noStore && bytes.Contains(data, []byte(want)) || noStore && string(data) != want) {
						t.Fatalf("credential %d on disk = %q, %v (no store %t)", i, data, readErr, noStore)
					}
				}
			},
			"save": func(t *rapid.T) {
				i, value := rapid.IntRange(0, len(files)-1).Draw(t, "which"), rapid.StringOfN(rapid.RuneFrom([]rune("abcXYZ019;=_-")), 8, 60, -1).Draw(t, "value")
				_ = files[i].Save(ctx, value)
				model[i] = value
			},
			"delete": func(t *rapid.T) { i := pick(t); _ = files[i].Delete(ctx); delete(model, i) },
		})
	})
}

func TestDeleteWaitsForAMigrationInProgress(t *testing.T) {
	dir, ctx := t.TempDir(), context.Background()
	rapid.Check(t, func(t *rapid.T) {
		path, value := filepath.Join(dir, "session.txt"), rapid.StringOfN(rapid.RuneFrom([]rune("abcXYZ019;=_-")), 8, 60, -1).Draw(t, "value")
		_ = os.WriteFile(path, []byte(value), 0o600)
		entered, release := make(chan struct{}), make(chan struct{})
		k := &keychain{secrets: map[string][]byte{}, entered: entered, open: release}
		loaded, deleted := make(chan error, 1), make(chan error, 1)
		go func() { _, err := (&File{Path: path, Keychain: k, Name: "s"}).Load(ctx); loaded <- err }()
		<-entered
		go func() { deleted <- (&File{Path: path, Keychain: k, Name: "s"}).Delete(ctx) }()
		time.Sleep(20 * time.Millisecond)
		close(release)
		loadErr, deleteErr := <-loaded, <-deleted
		_, statErr := os.Stat(path)
		if loadErr != nil || deleteErr != nil || !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("load=%v delete=%v stat=%v", loadErr, deleteErr, statErr)
		}
	})
}
