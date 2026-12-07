package componentupdate

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

const blockSize = 64 << 10

// Content-defined boundaries let unchanged sections keep their identity even
// when an earlier resource insertion moves both their source and target offsets.
const minChunk = 4 << 10
const chunkMask = (16 << 10) - 1

var chunkGear = func() (table [256]uint64) {
	for i := range table {
		x := uint64(i) + 0x9e3779b97f4a7c15
		x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
		x = (x ^ (x >> 27)) * 0x94d049bb133111eb
		table[i] = x ^ (x >> 31)
	}
	return
}()

func readChunk(in *bufio.Reader, block []byte) (int, error) {
	var hash uint64
	for i := range block {
		b, err := in.ReadByte()
		if err != nil {
			return i, err
		}
		block[i] = b
		hash = hash<<1 + chunkGear[b]
		if i+1 >= minChunk && hash&chunkMask == 0 {
			return i + 1, nil
		}
	}
	return len(block), nil
}

// WriteDelta emits COPY and DATA in the original launcher wire format.
func WriteDelta(out io.Writer, base, target *os.File) error {
	old := make(map[[32]byte]int64)
	block := make([]byte, blockSize)
	source := bufio.NewReaderSize(base, 256<<10)
	for offset := int64(0); ; {
		n, err := readChunk(source, block)
		if n > 0 {
			old[sha256.Sum256(block[:n])] = offset
			offset += int64(n)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	input := bufio.NewReaderSize(target, 256<<10)
	for {
		n, err := readChunk(input, block)
		if n > 0 {
			offset, copyBlock := old[sha256.Sum256(block[:n])]
			var head [13]byte
			head[0] = 1
			binary.LittleEndian.PutUint32(head[1:5], uint32(n))
			length := 5
			if copyBlock {
				head[0] = 0
				binary.LittleEndian.PutUint64(head[5:], uint64(offset))
				length = len(head)
			}
			if _, writeErr := out.Write(head[:length]); writeErr != nil {
				return writeErr
			}
			if !copyBlock {
				if _, writeErr := out.Write(block[:n]); writeErr != nil {
					return writeErr
				}
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func applyDelta(out io.Writer, patch io.Reader, base io.ReaderAt, expected, baseSize int64) error {
	input := bufio.NewReader(patch)
	for remaining := expected; remaining > 0; {
		var head [5]byte
		if _, err := io.ReadFull(input, head[:]); err != nil {
			return err
		}
		n := int64(binary.LittleEndian.Uint32(head[1:]))
		if n <= 0 || n > blockSize || n > remaining {
			return errors.New("差分数据长度无效")
		}
		var source io.Reader = input
		switch head[0] {
		case 0:
			var raw [8]byte
			if _, err := io.ReadFull(input, raw[:]); err != nil {
				return err
			}
			offset := int64(binary.LittleEndian.Uint64(raw[:]))
			if offset < 0 || offset > baseSize-n {
				return errors.New("差分源位置超出文件")
			}
			source = io.NewSectionReader(base, offset, n)
		case 1:
		default:
			return fmt.Errorf("未知差分操作 %d", head[0])
		}
		if _, err := io.CopyN(out, source, n); err != nil {
			return err
		}
		remaining -= n
	}
	if _, err := input.ReadByte(); err != io.EOF {
		return errors.New("差分数据结尾无效")
	}
	return nil
}
