package ops

import (
	"crypto/sha256"
	"encoding/hex"
)

// UploadName is what file.write calls a file next to its place until the last chunk is there. It is short enough for any file name.
func UploadName(base string) string {
	sum := sha256.Sum256([]byte(base))
	return ".bcp-upload-" + hex.EncodeToString(sum[:8])
}
