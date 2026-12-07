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

// WriteDelta writes independent COPY and DATA operations. Equal aligned blocks
// may be reused at any source offset. Publishers can discard a delta larger
// than the corresponding complete compressed component.
func WriteDelta(out io.Writer, base, target *os.File) error {
	old := make(map[[32]byte]int64)
	block := make([]byte, blockSize)
	for offset := int64(0); ; offset += blockSize {
		n, err := io.ReadFull(base, block)
		if n > 0 {
			old[sha256.Sum256(block[:n])] = offset
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			return err
		}
	}
	for {
		n, err := io.ReadFull(target, block)
		if n > 0 {
			offset, copyBlock := old[sha256.Sum256(block[:n])]
			op := byte(1)
			if copyBlock {
				op = 0
			}
			var head [13]byte
			head[0] = op
			binary.LittleEndian.PutUint32(head[1:5], uint32(n))
			binary.LittleEndian.PutUint64(head[5:], uint64(offset))
			length := 5
			if copyBlock {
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
		if err == io.EOF || err == io.ErrUnexpectedEOF {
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
