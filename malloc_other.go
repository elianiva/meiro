//go:build !linux || android

package main

func mmapLargeAllocations() {}

func releaseEmbedded([]byte) {}
