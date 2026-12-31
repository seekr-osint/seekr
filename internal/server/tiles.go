package server

import (
	"fmt"
	"net/http"
	"strconv"
	"sync"
)

// TileURL is the map tile source, replaceable in tests.
var TileURL = "https://tile.openstreetmap.org/%d/%d/%d.png"

// tileCache keeps recently used map tiles in memory, as OpenStreetMap's
// tile usage policy asks clients to cache.
type tileCache struct {
	mu    sync.Mutex
	tiles map[string][]byte
	order []string
}

const maxCachedTiles = 2000 // about 30 MB

func (c *tileCache) get(k string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.tiles[k]
	return b, ok
}

func (c *tileCache) put(k string, b []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tiles == nil {
		c.tiles = map[string][]byte{}
	}
	if _, ok := c.tiles[k]; ok {
		return
	}
	if len(c.order) >= maxCachedTiles {
		delete(c.tiles, c.order[0])
		c.order = c.order[1:]
	}
	c.tiles[k] = b
	c.order = append(c.order, k)
}

// handleTile serves OpenStreetMap tiles through seekr. The browser never
// contacts the tile server itself, so seekr's no-referrer policy can stay,
// requests use the configured proxy, and the tile server sees a proper
// User-Agent as its usage policy requires.
func (s *Server) handleTile(w http.ResponseWriter, r *http.Request) {
	z, err1 := strconv.Atoi(urlParam(r, "z"))
	x, err2 := strconv.Atoi(urlParam(r, "x"))
	y, err3 := strconv.Atoi(urlParam(r, "y"))
	if err1 != nil || err2 != nil || err3 != nil || z < 0 || z > 19 || x < 0 || y < 0 || x >= 1<<z || y >= 1<<z {
		http.Error(w, "invalid tile", http.StatusBadRequest)
		return
	}
	key := fmt.Sprintf("%d/%d/%d", z, x, y)
	data, ok := s.tiles.get(key)
	if !ok {
		resp, err := s.HTTP.Get(r.Context(), fmt.Sprintf(TileURL, z, x, y), map[string]string{
			"User-Agent": "seekr/" + s.Version + " (+https://github.com/seekr-osint/seekr)",
			"Accept":     "image/png",
		})
		if err != nil {
			http.Error(w, "tile server unreachable", http.StatusBadGateway)
			return
		}
		if resp.StatusCode != http.StatusOK {
			http.Error(w, fmt.Sprintf("tile server returned HTTP %d", resp.StatusCode), http.StatusBadGateway)
			return
		}
		data = resp.Body
		s.tiles.put(key, data)
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=604800")
	w.Write(data)
}
