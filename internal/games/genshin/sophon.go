package genshin

import (
	"encoding/binary"
	"fmt"
	"io"

	"github.com/klauspost/compress/zstd"
)

// SophonAssetTypeDir is the Sophon protobuf asset type bit/value representing a directory entry.
const SophonAssetTypeDir int32 = 0x40

var zstdMagic = [4]byte{0x28, 0xB5, 0x2F, 0xFD}

// SophonManifest represents the decoded Sophon chunk manifest (Starward SophonChunkManifest).
type SophonManifest struct {
	Assets []SophonAsset
}

// SophonAsset describes a single game file or directory in a Sophon manifest (SophonChunkFile).
type SophonAsset struct {
	Name   string
	Chunks []SophonChunk
	Type   int32
	Size   int64
	MD5    string
}

// SophonChunk describes a single content-addressed chunk belonging to a SophonAsset.
type SophonChunk struct {
	ID               string
	DecompressedMD5  string
	Offset           int64
	CompressedSize   int64
	DecompressedSize int64
	CompressedMD5    string
}

// IsZstdCompressed reports whether data begins with the 4-byte Zstandard frame magic number.
func IsZstdCompressed(data []byte) bool {
	return len(data) >= 4 &&
		data[0] == zstdMagic[0] &&
		data[1] == zstdMagic[1] &&
		data[2] == zstdMagic[2] &&
		data[3] == zstdMagic[3]
}

// DecompressZstd decompresses a Zstandard-compressed byte slice using klauspost/compress/zstd.
func DecompressZstd(data []byte) ([]byte, error) {
	dec, err := zstd.NewReader(nil)
	if err != nil {
		return nil, fmt.Errorf("create zstd decoder: %w", err)
	}
	defer dec.Close()
	out, err := dec.DecodeAll(data, nil)
	if err != nil {
		return nil, fmt.Errorf("zstd decompress: %w", err)
	}
	return out, nil
}

// DecodeSophonManifest decodes either a zstd-compressed or raw protobuf Sophon manifest.
func DecodeSophonManifest(data []byte) (*SophonManifest, error) {
	if len(data) == 0 {
		return &SophonManifest{}, nil
	}
	raw := data
	if IsZstdCompressed(data) {
		var err error
		raw, err = DecompressZstd(data)
		if err != nil {
			return nil, fmt.Errorf("decompress sophon manifest: %w", err)
		}
	}
	return ParseSophonManifestProto(raw)
}

// ParseSophonManifestProto decodes raw protobuf bytes into a SophonManifest without external protobuf dependencies.
// Wire format matches Starward.GameInstall/Sophon.proto:
//
//	message SophonChunkManifest { repeated SophonChunkFile chunk_files = 1; }
//	message SophonChunkFile     { string file=1; repeated SophonChunk chunks=2; int32 type=3; int64 size=4; string md5=5; }
//	message SophonChunk         { string id=1; string uncompressed_md5=2; int64 offset=3; int64 compressed_size=4; int64 uncompressed_size=5; uint64 unknown=6; string compressed_md5=7; }
func ParseSophonManifestProto(data []byte) (*SophonManifest, error) {
	manifest := &SophonManifest{}
	pos := 0
	for pos < len(data) {
		fieldNum, wireType, n, err := readProtoTag(data[pos:])
		if err != nil {
			return nil, fmt.Errorf("sophon manifest tag at %d: %w", pos, err)
		}
		pos += n

		if fieldNum == 1 && wireType == 2 {
			msgBytes, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return nil, fmt.Errorf("sophon asset bytes at %d: %w", pos, err)
			}
			pos += consumed

			asset, err := parseSophonAssetProto(msgBytes)
			if err != nil {
				return nil, fmt.Errorf("parse sophon asset: %w", err)
			}
			manifest.Assets = append(manifest.Assets, asset)
			continue
		}

		skipped, err := skipProtoField(data[pos:], wireType)
		if err != nil {
			return nil, fmt.Errorf("skip manifest field %d at %d: %w", fieldNum, pos, err)
		}
		pos += skipped
	}
	return manifest, nil
}

func parseSophonAssetProto(data []byte) (SophonAsset, error) {
	var asset SophonAsset
	pos := 0
	for pos < len(data) {
		fieldNum, wireType, n, err := readProtoTag(data[pos:])
		if err != nil {
			return asset, fmt.Errorf("asset tag at %d: %w", pos, err)
		}
		pos += n

		switch {
		case fieldNum == 1 && wireType == 2:
			b, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return asset, err
			}
			pos += consumed
			asset.Name = string(b)
		case fieldNum == 2 && wireType == 2:
			b, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return asset, err
			}
			pos += consumed
			chunk, err := parseSophonChunkProto(b)
			if err != nil {
				return asset, fmt.Errorf("parse sophon chunk: %w", err)
			}
			asset.Chunks = append(asset.Chunks, chunk)
		case fieldNum == 3 && wireType == 0:
			v, consumed, err := readProtoVarint(data[pos:])
			if err != nil {
				return asset, err
			}
			pos += consumed
			asset.Type = int32(v)
		case fieldNum == 4 && wireType == 0:
			v, consumed, err := readProtoVarint(data[pos:])
			if err != nil {
				return asset, err
			}
			pos += consumed
			asset.Size = int64(v)
		case fieldNum == 5 && wireType == 2:
			b, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return asset, err
			}
			pos += consumed
			asset.MD5 = string(b)
		default:
			skipped, err := skipProtoField(data[pos:], wireType)
			if err != nil {
				return asset, fmt.Errorf("skip asset field %d: %w", fieldNum, err)
			}
			pos += skipped
		}
	}
	return asset, nil
}

func parseSophonChunkProto(data []byte) (SophonChunk, error) {
	var chunk SophonChunk
	pos := 0
	for pos < len(data) {
		fieldNum, wireType, n, err := readProtoTag(data[pos:])
		if err != nil {
			return chunk, fmt.Errorf("chunk tag at %d: %w", pos, err)
		}
		pos += n

		switch {
		case fieldNum == 1 && wireType == 2:
			b, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return chunk, err
			}
			pos += consumed
			chunk.ID = string(b)
		case fieldNum == 2 && wireType == 2:
			b, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return chunk, err
			}
			pos += consumed
			chunk.DecompressedMD5 = string(b)
		case fieldNum == 3 && wireType == 0:
			v, consumed, err := readProtoVarint(data[pos:])
			if err != nil {
				return chunk, err
			}
			pos += consumed
			chunk.Offset = int64(v)
		case fieldNum == 4 && wireType == 0:
			v, consumed, err := readProtoVarint(data[pos:])
			if err != nil {
				return chunk, err
			}
			pos += consumed
			chunk.CompressedSize = int64(v)
		case fieldNum == 5 && wireType == 0:
			v, consumed, err := readProtoVarint(data[pos:])
			if err != nil {
				return chunk, err
			}
			pos += consumed
			chunk.DecompressedSize = int64(v)
		case fieldNum == 7 && wireType == 2:
			b, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return chunk, err
			}
			pos += consumed
			chunk.CompressedMD5 = string(b)
		default:
			skipped, err := skipProtoField(data[pos:], wireType)
			if err != nil {
				return chunk, fmt.Errorf("skip chunk field %d: %w", fieldNum, err)
			}
			pos += skipped
		}
	}
	return chunk, nil
}

func readProtoTag(b []byte) (fieldNum uint64, wireType uint8, n int, err error) {
	v, n, err := readProtoVarint(b)
	if err != nil {
		return 0, 0, 0, err
	}
	fieldNum = v >> 3
	wireType = uint8(v & 0x7)
	if fieldNum == 0 {
		return 0, 0, 0, fmt.Errorf("invalid protobuf field number 0")
	}
	return fieldNum, wireType, n, nil
}

func readProtoVarint(b []byte) (uint64, int, error) {
	v, n := binary.Uvarint(b)
	if n == 0 {
		return 0, 0, io.ErrUnexpectedEOF
	}
	if n < 0 {
		return 0, 0, fmt.Errorf("protobuf varint overflow")
	}
	return v, n, nil
}

func readProtoBytes(b []byte) ([]byte, int, error) {
	length, n, err := readProtoVarint(b)
	if err != nil {
		return nil, 0, err
	}
	if length > uint64(len(b)-n) {
		return nil, 0, io.ErrUnexpectedEOF
	}
	end := n + int(length)
	return b[n:end], end, nil
}

func skipProtoField(b []byte, wireType uint8) (int, error) {
	switch wireType {
	case 0: // varint
		_, n, err := readProtoVarint(b)
		return n, err
	case 1: // 64-bit
		if len(b) < 8 {
			return 0, io.ErrUnexpectedEOF
		}
		return 8, nil
	case 2: // length-delimited
		_, n, err := readProtoBytes(b)
		return n, err
	case 5: // 32-bit
		if len(b) < 4 {
			return 0, io.ErrUnexpectedEOF
		}
		return 4, nil
	default:
		return 0, fmt.Errorf("unsupported protobuf wire type %d", wireType)
	}
}
