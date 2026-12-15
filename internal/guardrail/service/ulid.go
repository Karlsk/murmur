package service

import (
	"crypto/rand"
	"time"
)

const crockfordBase32 = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// newEvidenceID 生成全局唯一不可变证据 ID：ev_<26位 Crockford Base32 ULID>（前 48 bit 毫秒时间戳 + 后 80 bit 加密随机数）。
// 纯 Go 标准库实现，零新增第三方依赖。
func newEvidenceID(now time.Time) string {
	var raw [16]byte
	ms := uint64(now.UTC().UnixMilli())
	raw[0] = byte(ms >> 40)
	raw[1] = byte(ms >> 32)
	raw[2] = byte(ms >> 24)
	raw[3] = byte(ms >> 16)
	raw[4] = byte(ms >> 8)
	raw[5] = byte(ms)
	_, _ = rand.Read(raw[6:])

	var out [29]byte
	out[0], out[1], out[2] = 'e', 'v', '_'
	// 48-bit timestamp → 10 Crockford Base32 chars
	out[3] = crockfordBase32[(raw[0]&224)>>5]
	out[4] = crockfordBase32[raw[0]&31]
	out[5] = crockfordBase32[(raw[1]&248)>>3]
	out[6] = crockfordBase32[((raw[1]&7)<<2)|((raw[2]&192)>>6)]
	out[7] = crockfordBase32[(raw[2]&62)>>1]
	out[8] = crockfordBase32[((raw[2]&1)<<4)|((raw[3]&240)>>4)]
	out[9] = crockfordBase32[((raw[3]&15)<<1)|((raw[4]&128)>>7)]
	out[10] = crockfordBase32[(raw[4]&124)>>2]
	out[11] = crockfordBase32[((raw[4]&3)<<3)|((raw[5]&224)>>5)]
	out[12] = crockfordBase32[raw[5]&31]
	// 80-bit entropy → 16 Crockford Base32 chars
	out[13] = crockfordBase32[(raw[6]&248)>>3]
	out[14] = crockfordBase32[((raw[6]&7)<<2)|((raw[7]&192)>>6)]
	out[15] = crockfordBase32[(raw[7]&62)>>1]
	out[16] = crockfordBase32[((raw[7]&1)<<4)|((raw[8]&240)>>4)]
	out[17] = crockfordBase32[((raw[8]&15)<<1)|((raw[9]&128)>>7)]
	out[18] = crockfordBase32[(raw[9]&124)>>2]
	out[19] = crockfordBase32[((raw[9]&3)<<3)|((raw[10]&224)>>5)]
	out[20] = crockfordBase32[raw[10]&31]
	out[21] = crockfordBase32[(raw[11]&248)>>3]
	out[22] = crockfordBase32[((raw[11]&7)<<2)|((raw[12]&192)>>6)]
	out[23] = crockfordBase32[(raw[12]&62)>>1]
	out[24] = crockfordBase32[((raw[12]&1)<<4)|((raw[13]&240)>>4)]
	out[25] = crockfordBase32[((raw[13]&15)<<1)|((raw[14]&128)>>7)]
	out[26] = crockfordBase32[(raw[14]&124)>>2]
	out[27] = crockfordBase32[((raw[14]&3)<<3)|((raw[15]&224)>>5)]
	out[28] = crockfordBase32[raw[15]&31]
	return string(out[:])
}
