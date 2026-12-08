//go:build linux && !android

package main

import "github.com/ebitengine/purego"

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
