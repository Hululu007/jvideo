package netease

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net/url"
	"strings"
)

const (
	weapiPresetKey = "0CoJUm6Qyw8W8jud"
	weapiIV        = "0102030405060708"
	weapiPubKeyHex = "010001"
	weapiModHex    = "00e0b509f6259df8642dbc35662901477df22677ec152b5ff68ace615bb7b725152b3ab17a876aea8a5aa76d2e417629ec4ee341f56135fccf695280104e0312ecbda92557c93870114af6c9d05c4f7f0c3685b7a46bee255932575cce10b424d813cfe4875d3e82047b97ddef52741d546b8e289dc6935b3ece0462db0a22b8e7"
	eapiKey        = "e82ckenh8dichen8"
	anonIDKey      = "3go8&$8*3*3h0k(2)2"
)

var (
	weapiRSAExp, _ = new(big.Int).SetString(weapiPubKeyHex, 16)
	weapiRSAMod, _ = new(big.Int).SetString(weapiModHex, 16)
)

func pkcs7Pad(src []byte, blockSize int) []byte {
	n := blockSize - len(src)%blockSize
	out := make([]byte, len(src)+n)
	copy(out, src)
	for i := len(src); i < len(out); i++ {
		out[i] = byte(n)
	}
	return out
}

func aesCBCEncrypt(plain, key, iv []byte) []byte {
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	padded := pkcs7Pad(plain, block.BlockSize())
	out := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, padded)
	return out
}

func aesECBEncrypt(plain, key []byte) []byte {
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	padded := pkcs7Pad(plain, block.BlockSize())
	out := make([]byte, len(padded))
	bs := block.BlockSize()
	for i := 0; i < len(padded); i += bs {
		block.Encrypt(out[i:i+bs], padded[i:i+bs])
	}
	return out
}

func randomAlnum(n int) []byte {
	const chars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	buf := make([]byte, n)
	raw := make([]byte, n)
	_, _ = rand.Read(raw)
	for i := range buf {
		buf[i] = chars[int(raw[i])%len(chars)]
	}
	return buf
}

func randomHexUpper(byteLen int) string {
	raw := make([]byte, byteLen)
	_, _ = rand.Read(raw)
	return strings.ToUpper(hex.EncodeToString(raw))
}

// weapiEncrypt encodes payload using NetEase Cloud Music's standard WEAPI
// double AES-128-CBC + unpadded RSA envelope.
func weapiEncrypt(obj any) (url.Values, error) {
	b, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	return weapiEncryptWithKey(b, randomAlnum(16)), nil
}

func weapiEncryptWithKey(plain, secKey []byte) url.Values {
	layer1 := base64.StdEncoding.EncodeToString(aesCBCEncrypt(plain, []byte(weapiPresetKey), []byte(weapiIV)))
	params := base64.StdEncoding.EncodeToString(aesCBCEncrypt([]byte(layer1), secKey, []byte(weapiIV)))

	rev := make([]byte, len(secKey))
	for i := range secKey {
		rev[i] = secKey[len(secKey)-1-i]
	}
	m := new(big.Int).SetBytes(rev)
	c := new(big.Int).Exp(m, weapiRSAExp, weapiRSAMod)
	return url.Values{
		"params":    {params},
		"encSecKey": {fmt.Sprintf("%0256x", c)},
	}
}

// eapiEncrypt encodes payload using NetEase Cloud Music's EAPI AES-128-ECB envelope.
func eapiEncrypt(apiPath string, obj any) (url.Values, error) {
	b, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	msg := fmt.Sprintf("nobody%suse%smd5forencrypt", apiPath, string(b))
	sum := md5.Sum([]byte(msg))
	text := fmt.Sprintf("%s-36cd479b6b5-%s-36cd479b6b5-%s", apiPath, string(b), hex.EncodeToString(sum[:]))
	enc := aesECBEncrypt([]byte(text), []byte(eapiKey))
	return url.Values{
		"params": {strings.ToUpper(hex.EncodeToString(enc))},
	}, nil
}

// cloudmusicEncodeID computes the anonymous register username token for a device ID.
func cloudmusicEncodeID(deviceID string) string {
	xored := make([]byte, len(deviceID))
	for i := 0; i < len(deviceID); i++ {
		xored[i] = deviceID[i] ^ anonIDKey[i%len(anonIDKey)]
	}
	sum := md5.Sum(xored)
	b64 := base64.StdEncoding.EncodeToString(sum[:])
	return base64.StdEncoding.EncodeToString([]byte(deviceID + " " + b64))
}
