package fsutil

import (
	"log"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

func WriteFileAtomic(path string, data []byte, perm os.FileMode) (err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(file.Name())
		}
	}()
	if _, err = file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err = file.Chmod(perm); err != nil {
		_ = file.Close()
		return err
	}
	if err = file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

// DamagedSuffix is what SetAside adds to a file's name, before a number.
const DamagedSuffix = ".damaged-"

// SetAside keeps a file that could not be read out of the way of the next
// save. data is what was read of it, if anything.
func SetAside(path string, data []byte) {
	aside := path + DamagedSuffix + strconv.FormatInt(time.Now().UnixNano(), 10)
	err := os.Rename(path, aside)
	if err != nil {
		// Another program may hold the file open.
		err = os.WriteFile(aside, data, 0o600)
	}
	if err != nil {
		log.Printf("setting the damaged %s aside: %v", path, err)
		return
	}
	log.Printf("kept the damaged %s as %s", path, aside)
}

func RemoveAll(directory string) {
	if err := os.RemoveAll(directory); err != nil {
		log.Printf("removing %s: %v", directory, err)
	}
}

// Writer runs writes in the background, one at a time and at least a delay
// apart. A Save replaces the write still waiting.
type Writer struct {
	mu      sync.Mutex
	next    func() error
	running bool
	done    chan struct{}
	flush   chan struct{}
}

func (w *Writer) Save(delay time.Duration, label string, write func() error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.next = write
	if w.running {
		return
	}
	w.running, w.done, w.flush = true, make(chan struct{}), make(chan struct{}, 1)
	go w.drain(delay, label, w.done, w.flush)
}

func (w *Writer) drain(delay time.Duration, label string, done, flush chan struct{}) {
	defer close(done)
	for {
		w.mu.Lock()
		if w.next == nil {
			w.running = false
			w.mu.Unlock()
			return
		}
		w.mu.Unlock()
		select {
		case <-time.After(delay):
		case <-flush:
		}

		w.mu.Lock()
		write := w.next
		w.next = nil
		w.mu.Unlock()
		if err := write(); err != nil {
			log.Printf("%s: %v", label, err)
		}
	}
}

func (w *Writer) Pending() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.running
}

// Wait cuts the delay short and returns once nothing is left to write.
func (w *Writer) Wait() {
	w.mu.Lock()
	if !w.running {
		w.mu.Unlock()
		return
	}
	done := w.done
	select {
	case w.flush <- struct{}{}:
	default:
	}
	w.mu.Unlock()
	<-done
}
