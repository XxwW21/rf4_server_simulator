package componentupdate

import (
	"bytes"
	"crypto/sha256"
	"io"
	"math/rand/v2"
	"os"
	"testing"
)

func TestDeltaKeepsBlocksAfterNonalignedInsertion(t *testing.T) {
	base, err := os.CreateTemp(t.TempDir(), "base")
	must(t, err)
	defer base.Close()
	target, err := os.CreateTemp(t.TempDir(), "target")
	must(t, err)
	defer target.Close()
	data := make([]byte, 32*blockSize)
	rng := rand.NewChaCha8([32]byte{0x42})
	_, _ = rng.Read(data)
	edited := bytes.Join([][]byte{data[:50000], []byte("inserted bytes"), data[50000:]}, nil)
	_, err = base.Write(data)
	must(t, err)
	_, err = target.Write(edited)
	must(t, err)
	_, err = base.Seek(0, io.SeekStart)
	must(t, err)
	_, err = target.Seek(0, io.SeekStart)
	must(t, err)
	var delta, restored bytes.Buffer
	must(t, WriteDelta(&delta, base, target))
	if delta.Len() > len(edited)/4 {
		t.Fatalf("unaligned insertion lost reuse of unchanged data: %d bytes", delta.Len())
	}
	must(t, applyDelta(&restored, &delta, base, int64(len(edited)), int64(len(data))))
	if sha256.Sum256(restored.Bytes()) != sha256.Sum256(edited) {
		t.Fatal("delta did not reconstruct the verified target")
	}
}
