package gameserver

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"sync"

	"github.com/ulikunitz/xz/lzma"
	"rf4server/internal/store"
)

type giftPondWireConfig struct {
	products, maps []byte
}

var giftPondWireCache struct {
	sync.Mutex
	price, duration int64
	config          *giftPondWireConfig
}

// Keep 1/5 and 1/4 on the same price snapshot for the client's handshake.
func (s *Session) giftPondWire() *giftPondWireConfig {
	s.giftPondWireOnce.Do(func() {
		if s.Srv == nil || s.Srv.DB == nil {
			return
		}
		ctx := s.pushCtx()
		price, err := store.GiftPondPrice(ctx, s.Srv.DB.SQL)
		if err == nil && price > 0 {
			var duration int64
			duration, err = store.GiftPondDuration(ctx, s.Srv.DB.SQL)
			if err == nil {
				s.giftPondConfig, err = getGiftPondWire(price, duration)
			}
		}
		if err != nil {
			s.log.Warn("生成福袋地图客户端配置失败", "err", err)
		}
	})
	return s.giftPondConfig
}

func getGiftPondWire(price, duration int64) (*giftPondWireConfig, error) {
	giftPondWireCache.Lock()
	defer giftPondWireCache.Unlock()
	if giftPondWireCache.price == price && giftPondWireCache.duration == duration && giftPondWireCache.config != nil {
		return giftPondWireCache.config, nil
	}
	products, err := patchGiftPondBlob(1, func(data []byte) ([]byte, error) { return addGiftPondProduct(data, duration) })
	if err != nil {
		return nil, err
	}
	maps, err := patchGiftPondBlob(6, func(data []byte) ([]byte, error) { return addGiftPondOffer(data, price, duration) })
	if err != nil {
		return nil, err
	}
	config := &giftPondWireConfig{products: products, maps: maps}
	giftPondWireCache.price, giftPondWireCache.duration, giftPondWireCache.config = price, duration, config
	return config, nil
}

func (c *giftPondWireConfig) blob(typ int) []byte {
	if c != nil {
		switch typ {
		case 1:
			return c.products
		case 6:
			return c.maps
		}
	}
	return nil
}

func (c *giftPondWireConfig) updateVersions(versions [][]byte) {
	if c == nil || len(versions) < 6 {
		return
	}
	for _, typ := range []int{1, 6} {
		digest := sha1.Sum(c.blob(typ))
		versions[typ-1] = []byte(hex.EncodeToString(digest[:]))
	}
}

func patchGiftPondBlob(typ int, patch func([]byte) ([]byte, error)) ([]byte, error) {
	raw, err := configBlob(typ)
	if err != nil {
		return nil, err
	}
	// Stock blobs are padded after the compressed stream and use the LZMA
	// header's decoded size to delimit the records.
	decodedSize := binary.LittleEndian.Uint64(raw[5:13])
	reader, err := lzma.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	data := make([]byte, decodedSize)
	if _, err := io.ReadFull(reader, data); err != nil {
		return nil, fmt.Errorf("解码客户端配置 %d: %w", typ, err)
	}
	data, err = patch(data)
	if err != nil {
		return nil, err
	}
	properties, err := lzma.PropertiesForCode(raw[0])
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	options := lzma.WriterConfig{Properties: &properties, DictCap: int(binary.LittleEndian.Uint32(raw[1:5])), Size: int64(len(data))}
	writer, err := options.NewWriter(&out)
	if err != nil {
		return nil, err
	}
	if _, err := writer.Write(data); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	if pad := len(raw) - out.Len(); pad > 0 {
		out.Write(make([]byte, pad))
	}
	return out.Bytes(), nil
}

func appendGiftPondString(dst []byte, value string) []byte {
	return append(append(dst, byte(len(value))), value...)
}

func addGiftPondProduct(data []byte, duration int64) ([]byte, error) {
	// The 12055 template is the stock Norway Sea five-day tour. The trailing
	// flags and category match that record in the embedded 4.0.25034 catalog.
	const countOffset = 5 // 0x03, len("394"), "394", uint16 array length
	const productID = 16434
	if !bytes.HasPrefix(data, []byte{3, 3, '3', '9', '4'}) || len(data) <= countOffset+2 {
		return nil, fmt.Errorf("客户端商品目录不含 394 数组")
	}
	count := binary.LittleEndian.Uint16(data[countOffset:])
	record := binary.LittleEndian.AppendUint32([]byte{1}, 12055)
	record = appendGiftPondString(append(record, 5), store.GiftPondLevel)
	durationOffset := len(record)
	record = binary.LittleEndian.AppendUint32(record, uint32(tripGameMin(duration)))
	record = binary.LittleEndian.AppendUint32(append(record, 39), productID)
	nameOffset := len(record)
	record = appendGiftPondString(record, "tour_gift_pond_30")
	record = appendGiftPondString(append(record, 0xff), "admin_gift_pond")
	tail, _ := hex.DecodeString("00000000000000000000000000400001ff")
	record = append(record, tail...)
	if !bytes.Contains(data, []byte("tour_norw_sea_120")) {
		return nil, fmt.Errorf("客户端商品目录与福袋钓鱼游模板不符")
	}
	// An extended catalog already includes the tour at its original ID.
	// Update that record in place so appended equipment keeps its own IDs.
	if count > productID {
		name := appendGiftPondString(nil, "tour_gift_pond_30")
		start := bytes.Index(data, name) - nameOffset
		end := start + len(record)
		if start < countOffset+2 || end > len(data) || bytes.Count(data, name) != 1 ||
			!bytes.Equal(data[start:start+durationOffset], record[:durationOffset]) ||
			!bytes.Equal(data[start+durationOffset+4:end], record[durationOffset+4:]) {
			return nil, fmt.Errorf("客户端扩展目录中的福袋钓鱼游条目不匹配")
		}
		copy(data[start:end], record)
		return data, nil
	}
	if count != productID || bytes.Contains(data, []byte("tour_gift_pond_30")) {
		return nil, fmt.Errorf("客户端商品目录的原始条目数变更: %d", count)
	}
	binary.LittleEndian.PutUint16(data[countOffset:], count+1)
	return append(append(data, record...), 1), nil
}

func addGiftPondOffer(data []byte, price, duration int64) ([]byte, error) {
	location := binary.LittleEndian.AppendUint32(nil, 209)
	location = appendGiftPondString(location, store.GiftPondLevel)
	start := bytes.Index(data, location)
	// A type-209 location's f8 follows f1 u32, f2 byte and f3..f7 u64.
	offset := start + len(location) + 4 + 1 + 5*8
	if start < 0 || offset >= len(data) || data[offset] != 0 {
		return nil, fmt.Errorf("客户端地图目录与惩戒池塘模板不符")
	}
	offer := binary.LittleEndian.AppendUint32([]byte{1}, 1505)
	offer = appendGiftPondString(offer, store.GiftPondLevel)
	offer = binary.LittleEndian.AppendUint32(offer, uint32(tripGameMin(duration)))
	offer = binary.LittleEndian.AppendUint64(offer, 0)
	offer = binary.LittleEndian.AppendUint64(offer, uint64(price))
	updated := make([]byte, 0, len(data)+len(offer)-1)
	updated = append(updated, data[:offset]...)
	updated = append(updated, offer...)
	return append(updated, data[offset+1:]...), nil
}
