package recorder

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/hex"
	"fmt"
	"srtransky/internal/httpx"
	"srtransky/internal/m3u8"
	"strings"
	"time"
)

func (r *Recorder) getKey(ctx context.Context, uri string) ([]byte, error) {
	r.keyMu.Lock()
	key, ok := r.keyCache[uri]
	r.keyMu.Unlock()
	if ok {
		return key, nil
	}
	res := httpx.Get(ctx, uri, httpx.Options{Timeout: 15 * time.Second})
	if res.Status != 200 {
		if res.Err != nil {
			return nil, res.Err
		}
		return nil, fmt.Errorf("key HTTP %d", res.Status)
	}
	r.keyMu.Lock()
	r.keyCache[uri] = res.Body
	r.keyMu.Unlock()
	return res.Body, nil
}

func ivFromSeq(seq int) []byte {
	buf := make([]byte, 16)
	u := uint64(seq)
	for i := 0; i < 8; i++ {
		buf[15-i] = byte(u >> (8 * i))
	}
	return buf
}

func pkcs7Unpad(data []byte) ([]byte, error) {
	if len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("invalid padding size")
	}
	pad := int(data[len(data)-1])
	if pad == 0 || pad > aes.BlockSize || pad > len(data) {
		return nil, fmt.Errorf("invalid padding")
	}
	for i := 0; i < pad; i++ {
		if data[len(data)-1-i] != byte(pad) {
			return nil, fmt.Errorf("invalid padding")
		}
	}
	return data[:len(data)-pad], nil
}

func (r *Recorder) decrypt(ctx context.Context, data []byte, keyInfo *m3u8.KeyInfo, seq int) ([]byte, error) {
	key, err := r.getKey(ctx, keyInfo.URI)
	if err != nil {
		return nil, err
	}
	if len(key) != 16 {
		return nil, fmt.Errorf("AES-128 key length %d", len(key))
	}
	var iv []byte
	if keyInfo.IV != "" {
		hexIV := strings.TrimPrefix(strings.TrimPrefix(keyInfo.IV, "0x"), "0X")
		iv, err = hex.DecodeString(hexIV)
		if err != nil {
			return nil, err
		}
	} else {
		iv = ivFromSeq(seq)
	}
	if len(iv) != aes.BlockSize {
		return nil, fmt.Errorf("invalid IV length %d", len(iv))
	}
	if len(data)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("ciphertext is not a multiple of block size")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, data)
	return pkcs7Unpad(out)
}
