package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"time"
)

const (
	cacheList    = "epdk_list.json"
	cacheDetails = "epdk_details.json"
	cacheCenter  = "center.json"
	detailsAge   = 90 * 24 * time.Hour
	pricesAge    = 14 * 24 * time.Hour
	detailsMax   = 15000
)

func cachePath(dir, name string) string {
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, name)
}

func readJSON(path string, out any) bool {
	if path == "" {
		return false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	if err := json.Unmarshal(raw, out); err != nil {
		log.Printf("cache %s: %v", path, err)
		return false
	}
	return true
}

func readCache(dir, name string, out any) bool {
	return readJSON(cachePath(dir, name), out)
}

func writeCache(dir, name string, value any) {
	if dir == "" {
		return
	}
	raw, err := json.Marshal(value)
	if err == nil {
		_, err = WriteIfChanged(filepath.Join(dir, name), raw)
	}
	if err != nil {
		log.Printf("cache %s: %v", name, err)
	}
}

func clearTemporary(dirs ...string) {
	for _, dir := range dirs {
		left, _ := filepath.Glob(filepath.Join(dir, temporaryPrefix+"*"))
		for _, path := range left {
			os.Remove(path)
		}
	}
}
