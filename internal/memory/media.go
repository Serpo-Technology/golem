package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	DefaultMaxMediaFileBytes  int64 = 8 * 1024 * 1024
	DefaultMaxMediaTotalBytes int64 = 256 * 1024 * 1024
)

// MediaStore is the content-addressed folder behind perception: the bytes a
// transducer captioned, an image, an audio clip, a document, kept on disk under
// the hash of their own content. The hash is the name, so a fragment's media
// reference can never dangle and identical media is stored once. The brain
// never reasons over these bytes; it reasons over the caption the transducer
// produced from them. The reference is only the handle that lets a transducer
// look again, for a detail the first pass dropped or a better captioner later.
type MediaStore struct {
	dir           string
	maxFileBytes  int64
	maxTotalBytes int64
}

// OpenMediaStore prepares the media folder under a home directory.
func OpenMediaStore(home string) (*MediaStore, error) {
	dir := filepath.Join(home, "media")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &MediaStore{
		dir:           dir,
		maxFileBytes:  DefaultMaxMediaFileBytes,
		maxTotalBytes: DefaultMaxMediaTotalBytes,
	}, nil
}

// SetLimits updates per-file and total folder byte caps for the media store.
// Zero disables the corresponding cap; negative values leave the cap unchanged.
func (m *MediaStore) SetLimits(maxFileBytes, maxTotalBytes int64) {
	if maxFileBytes >= 0 {
		m.maxFileBytes = maxFileBytes
	}
	if maxTotalBytes >= 0 {
		m.maxTotalBytes = maxTotalBytes
	}
}

// Put stores bytes under the hex of their sha256 and returns that hash, writing
// the file only when it is new so identical media dedupes. The write lands
// through a temp rename, so a kill mid-write cannot leave a torn blob under a
// hash that claims to be whole.
func (m *MediaStore) Put(data []byte) (string, error) {
	if m.maxFileBytes > 0 && int64(len(data)) > m.maxFileBytes {
		return "", fmt.Errorf("media blob %d bytes exceeds limit %d", len(data), m.maxFileBytes)
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	path := filepath.Join(m.dir, hash)
	if _, err := os.Stat(path); err == nil {
		return hash, nil
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", err
	}
	m.pruneToLimit(hash)
	return hash, nil
}

type mediaEntry struct {
	name    string
	path    string
	size    int64
	modTime time.Time
}

func (m *MediaStore) pruneToLimit(keepHash string) {
	if m.maxTotalBytes <= 0 {
		return
	}
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		return
	}
	var total int64
	items := make([]mediaEntry, 0, len(entries))
	for _, de := range entries {
		if de.IsDir() || strings.HasSuffix(de.Name(), ".tmp") {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		sz := info.Size()
		total += sz
		items = append(items, mediaEntry{
			name:    de.Name(),
			path:    filepath.Join(m.dir, de.Name()),
			size:    sz,
			modTime: info.ModTime(),
		})
	}
	if total <= m.maxTotalBytes {
		return
	}
	sort.Slice(items, func(i, j int) bool {
		if !items[i].modTime.Equal(items[j].modTime) {
			return items[i].modTime.Before(items[j].modTime)
		}
		return items[i].name < items[j].name
	})
	for _, it := range items {
		if total <= m.maxTotalBytes {
			break
		}
		if it.name == keepHash {
			continue
		}
		if err := os.Remove(it.path); err == nil {
			total -= it.size
		}
	}
}

// Path is where a hash's bytes live, whether or not they are present.
func (m *MediaStore) Path(hash string) string {
	return filepath.Join(m.dir, hash)
}

// Has reports whether a hash's bytes are on disk.
func (m *MediaStore) Has(hash string) bool {
	if hash == "" {
		return false
	}
	_, err := os.Stat(m.Path(hash))
	return err == nil
}

// SetMedia records that an episode's perception kept media of a given content
// hash and mime type, so the raw can be re-examined later. It is a sparse side
// table on the fragment graph: only a perceptual moment carries one.
func (s *Store) SetMedia(fragmentID uint64, hash, mime string) error {
	_, err := s.db.Exec(
		`INSERT OR REPLACE INTO media (fragment_id, hash, mime) VALUES (?, ?, ?)`,
		fragmentID, hash, mime)
	return err
}

// Media reads an episode's media reference; ok is false when it kept none.
func (s *Store) Media(fragmentID uint64) (hash, mime string, ok bool) {
	row := s.db.QueryRow(`SELECT hash, mime FROM media WHERE fragment_id = ?`, fragmentID)
	if err := row.Scan(&hash, &mime); err != nil {
		return "", "", false
	}
	return hash, mime, true
}
