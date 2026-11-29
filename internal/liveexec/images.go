package liveexec

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
)

// LoadImages returns the default images, with the entries of path (a JSON
// object {specId: imageId}) added or replacing them. An empty path gives the
// defaults.
func LoadImages(path string) (map[string]string, error) {
	images := maps.Clone(DefaultImages)
	if path == "" {
		return images, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var extra map[string]string
	if err := json.Unmarshal(b, &extra); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for k, v := range extra {
		if v == "" {
			delete(images, k)
		} else {
			images[k] = v
		}
	}
	return images, nil
}
