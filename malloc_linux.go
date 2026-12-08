//go:build linux && !android

package main

import (
	"os"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
)

// mmapLargeAllocations makes glibc give allocations of 256 KiB or more
// their own mappings, returned to the system when freed. By default glibc
// raises that threshold after the first large free, so the window-sized
// frame buffers GTK frees stay in the heap: about 10 MB idle, measured.
func mmapLargeAllocations() {
	libc, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return
	}
	mallopt, err := purego.Dlsym(libc, "mallopt")
	if err != nil {
		return
	}
	mMmapThreshold := -3
	purego.SyscallN(mallopt, uintptr(mMmapThreshold), 256<<10)
}

// releaseEmbedded drops the pages of data, which go:embed put in the
// executable, from memory. They are the file's pages, never written, so
// a later read brings them back from the file. On Linux a registered font
// is read from a copy in the cache directory, which leaves the 5 MB in
// the executable unread after registration.
func releaseEmbedded(data []byte) {
	page := uintptr(os.Getpagesize())
	at := uintptr(unsafe.Pointer(unsafe.SliceData(data)))
	skip := (page - at%page) % page // to the first whole page
	if uintptr(len(data)) <= skip+page {
		return
	}
	n := (uintptr(len(data)) - skip) &^ (page - 1)
	_ = syscall.Madvise(data[skip:skip+n], syscall.MADV_DONTNEED)
}
