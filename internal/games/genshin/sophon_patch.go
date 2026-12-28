package genshin

import (
	"fmt"
)

// SophonPatchModeHdiffZstd is the SophonPatchManifest.patch_mode value indicating HDIFF13+zstd patches
// even when original_file_name is empty (matching Starward.GameInstall/Sophon.proto).
const SophonPatchModeHdiffZstd int32 = 2

// SophonPatchManifest represents the decoded Sophon patch manifest (Starward SophonPatchManifest).
type SophonPatchManifest struct {
	PatchAssets  []SophonPatchAsset
	DeleteAssets []SophonDeleteAsset
	PatchMode    int32
}

// SophonPatchAsset describes a target game file and its version-keyed patch entries (SophonPatchFile).
type SophonPatchAsset struct {
	AssetName    string
	AssetSize    int64
	AssetHashMD5 string
	Patches      map[string]SophonPatchInfo
}

// SophonPatchInfo describes a single diff slice inside a Sophon patch bundle (SophonDiffFile).
type SophonPatchInfo struct {
	PatchName        string
	PatchVersionTag  string
	PatchBuildID     string
	PatchFileSize    int64
	PatchFileMD5     string
	PatchOffset      int64
	PatchLength      int64
	OriginalFileName string
	OriginalFileSize int64
	OriginalFileMD5  string
}

// SophonDeleteAsset lists deprecated game files to delete when updating from VersionTag (SophonPatchDeleteTag).
type SophonDeleteAsset struct {
	VersionTag string
	Files      []string
}

// DecodeSophonPatchManifest decodes either a zstd-compressed or raw protobuf Sophon patch manifest.
func DecodeSophonPatchManifest(data []byte) (*SophonPatchManifest, error) {
	if len(data) == 0 {
		return &SophonPatchManifest{}, nil
	}
	raw := data
	if IsZstdCompressed(data) {
		var err error
		raw, err = DecompressZstd(data)
		if err != nil {
			return nil, fmt.Errorf("decompress sophon patch manifest: %w", err)
		}
	}
	return ParseSophonPatchManifestProto(raw)
}

// ParseSophonPatchManifestProto decodes raw protobuf bytes into a SophonPatchManifest without external protobuf dependencies.
// Wire format matches Starward.GameInstall/Sophon.proto:
//
//	message SophonPatchManifest {
//	  repeated SophonPatchFile      patch_files = 1;
//	  repeated SophonPatchDeleteTag delete_tags = 2;
//	  int32                         patch_mode  = 3;
//	}
//	message SophonPatchFile {
//	  string                  file  = 1;
//	  int64                   size  = 2;
//	  string                  md5   = 3;
//	  repeated SophonDiffInfo diffs = 4;
//	}
//	message SophonDiffInfo {
//	  string         tag       = 1;
//	  SophonDiffFile diff_file = 2;
//	}
//	message SophonDiffFile {
//	  string id                 = 1;
//	  string tag                = 2;
//	  string build_id           = 3;
//	  int64  diff_file_size     = 4;
//	  string diff_file_md5      = 5;
//	  int64  diff_offset        = 6;
//	  int64  diff_length        = 7;
//	  string original_file_name = 8;
//	  int64  original_file_size = 9;
//	  string original_file_md5  = 10;
//	}
//	message SophonPatchDeleteTag {
//	  string                          tag               = 1;
//	  SophonPatchDeleteFileCollection delete_collection = 2;
//	}
//	message SophonPatchDeleteFileCollection {
//	  repeated SophonPatchDeleteFile delete_files = 1;
//	}
//	message SophonPatchDeleteFile {
//	  string file = 1;
//	  int64  size = 2;
//	  string md5  = 3;
//	}
func ParseSophonPatchManifestProto(data []byte) (*SophonPatchManifest, error) {
	manifest := &SophonPatchManifest{}
	pos := 0
	for pos < len(data) {
		fieldNum, wireType, n, err := readProtoTag(data[pos:])
		if err != nil {
			return nil, fmt.Errorf("sophon patch manifest tag at %d: %w", pos, err)
		}
		pos += n

		switch {
		case fieldNum == 1 && wireType == 2:
			msgBytes, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return nil, fmt.Errorf("sophon patch asset bytes at %d: %w", pos, err)
			}
			pos += consumed

			asset, err := parseSophonPatchAssetProto(msgBytes)
			if err != nil {
				return nil, fmt.Errorf("parse sophon patch asset: %w", err)
			}
			manifest.PatchAssets = append(manifest.PatchAssets, asset)
		case fieldNum == 2 && wireType == 2:
			msgBytes, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return nil, fmt.Errorf("sophon delete asset bytes at %d: %w", pos, err)
			}
			pos += consumed

			del, err := parseSophonDeleteAssetProto(msgBytes)
			if err != nil {
				return nil, fmt.Errorf("parse sophon delete asset: %w", err)
			}
			manifest.DeleteAssets = append(manifest.DeleteAssets, del)
		case fieldNum == 3 && wireType == 0:
			v, consumed, err := readProtoVarint(data[pos:])
			if err != nil {
				return nil, fmt.Errorf("sophon patch mode varint at %d: %w", pos, err)
			}
			pos += consumed
			manifest.PatchMode = int32(v)
		default:
			skipped, err := skipProtoField(data[pos:], wireType)
			if err != nil {
				return nil, fmt.Errorf("skip patch manifest field %d at %d: %w", fieldNum, pos, err)
			}
			pos += skipped
		}
	}
	return manifest, nil
}

func parseSophonPatchAssetProto(data []byte) (SophonPatchAsset, error) {
	var asset SophonPatchAsset
	pos := 0
	for pos < len(data) {
		fieldNum, wireType, n, err := readProtoTag(data[pos:])
		if err != nil {
			return asset, fmt.Errorf("patch asset tag at %d: %w", pos, err)
		}
		pos += n

		switch {
		case fieldNum == 1 && wireType == 2:
			b, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return asset, err
			}
			pos += consumed
			asset.AssetName = string(b)
		case fieldNum == 2 && wireType == 0:
			v, consumed, err := readProtoVarint(data[pos:])
			if err != nil {
				return asset, err
			}
			pos += consumed
			asset.AssetSize = int64(v)
		case fieldNum == 3 && wireType == 2:
			b, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return asset, err
			}
			pos += consumed
			asset.AssetHashMD5 = string(b)
		case fieldNum == 4 && wireType == 2:
			b, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return asset, err
			}
			pos += consumed
			tag, info, err := parseSophonDiffInfoProto(b)
			if err != nil {
				return asset, fmt.Errorf("parse sophon diff entry: %w", err)
			}
			if asset.Patches == nil {
				asset.Patches = make(map[string]SophonPatchInfo)
			}
			asset.Patches[tag] = info
		default:
			skipped, err := skipProtoField(data[pos:], wireType)
			if err != nil {
				return asset, fmt.Errorf("skip patch asset field %d: %w", fieldNum, err)
			}
			pos += skipped
		}
	}
	return asset, nil
}

func parseSophonDiffInfoProto(data []byte) (string, SophonPatchInfo, error) {
	var (
		tag  string
		info SophonPatchInfo
	)
	pos := 0
	for pos < len(data) {
		fieldNum, wireType, n, err := readProtoTag(data[pos:])
		if err != nil {
			return "", info, fmt.Errorf("diff info tag at %d: %w", pos, err)
		}
		pos += n

		switch {
		case fieldNum == 1 && wireType == 2:
			b, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return "", info, err
			}
			pos += consumed
			tag = string(b)
		case fieldNum == 2 && wireType == 2:
			b, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return "", info, err
			}
			pos += consumed
			parsed, err := parseSophonPatchInfoProto(b)
			if err != nil {
				return "", info, fmt.Errorf("parse sophon diff file: %w", err)
			}
			info = parsed
		default:
			skipped, err := skipProtoField(data[pos:], wireType)
			if err != nil {
				return "", info, fmt.Errorf("skip diff info field %d: %w", fieldNum, err)
			}
			pos += skipped
		}
	}
	return tag, info, nil
}

func parseSophonPatchInfoProto(data []byte) (SophonPatchInfo, error) {
	var info SophonPatchInfo
	pos := 0
	for pos < len(data) {
		fieldNum, wireType, n, err := readProtoTag(data[pos:])
		if err != nil {
			return info, fmt.Errorf("diff file tag at %d: %w", pos, err)
		}
		pos += n

		switch {
		case fieldNum == 1 && wireType == 2:
			b, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return info, err
			}
			pos += consumed
			info.PatchName = string(b)
		case fieldNum == 2 && wireType == 2:
			b, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return info, err
			}
			pos += consumed
			info.PatchVersionTag = string(b)
		case fieldNum == 3 && wireType == 2:
			b, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return info, err
			}
			pos += consumed
			info.PatchBuildID = string(b)
		case fieldNum == 4 && wireType == 0:
			v, consumed, err := readProtoVarint(data[pos:])
			if err != nil {
				return info, err
			}
			pos += consumed
			info.PatchFileSize = int64(v)
		case fieldNum == 5 && wireType == 2:
			b, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return info, err
			}
			pos += consumed
			info.PatchFileMD5 = string(b)
		case fieldNum == 6 && wireType == 0:
			v, consumed, err := readProtoVarint(data[pos:])
			if err != nil {
				return info, err
			}
			pos += consumed
			info.PatchOffset = int64(v)
		case fieldNum == 7 && wireType == 0:
			v, consumed, err := readProtoVarint(data[pos:])
			if err != nil {
				return info, err
			}
			pos += consumed
			info.PatchLength = int64(v)
		case fieldNum == 8 && wireType == 2:
			b, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return info, err
			}
			pos += consumed
			info.OriginalFileName = string(b)
		case fieldNum == 9 && wireType == 0:
			v, consumed, err := readProtoVarint(data[pos:])
			if err != nil {
				return info, err
			}
			pos += consumed
			info.OriginalFileSize = int64(v)
		case fieldNum == 10 && wireType == 2:
			b, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return info, err
			}
			pos += consumed
			info.OriginalFileMD5 = string(b)
		default:
			skipped, err := skipProtoField(data[pos:], wireType)
			if err != nil {
				return info, fmt.Errorf("skip diff file field %d: %w", fieldNum, err)
			}
			pos += skipped
		}
	}
	return info, nil
}

func parseSophonDeleteAssetProto(data []byte) (SophonDeleteAsset, error) {
	var del SophonDeleteAsset
	pos := 0
	for pos < len(data) {
		fieldNum, wireType, n, err := readProtoTag(data[pos:])
		if err != nil {
			return del, fmt.Errorf("delete tag at %d: %w", pos, err)
		}
		pos += n

		switch {
		case fieldNum == 1 && wireType == 2:
			b, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return del, err
			}
			pos += consumed
			del.VersionTag = string(b)
		case fieldNum == 2 && wireType == 2:
			b, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return del, err
			}
			pos += consumed
			files, err := parseSophonDeleteCollectionProto(b)
			if err != nil {
				return del, fmt.Errorf("parse sophon delete collection: %w", err)
			}
			del.Files = append(del.Files, files...)
		default:
			skipped, err := skipProtoField(data[pos:], wireType)
			if err != nil {
				return del, fmt.Errorf("skip delete tag field %d: %w", fieldNum, err)
			}
			pos += skipped
		}
	}
	return del, nil
}

func parseSophonDeleteCollectionProto(data []byte) ([]string, error) {
	var files []string
	pos := 0
	for pos < len(data) {
		fieldNum, wireType, n, err := readProtoTag(data[pos:])
		if err != nil {
			return nil, fmt.Errorf("delete collection tag at %d: %w", pos, err)
		}
		pos += n

		if fieldNum == 1 && wireType == 2 {
			b, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return nil, err
			}
			pos += consumed
			name, err := parseSophonDeleteFileProto(b)
			if err != nil {
				return nil, fmt.Errorf("parse sophon delete file: %w", err)
			}
			if name != "" {
				files = append(files, name)
			}
			continue
		}

		skipped, err := skipProtoField(data[pos:], wireType)
		if err != nil {
			return nil, fmt.Errorf("skip delete collection field %d: %w", fieldNum, err)
		}
		pos += skipped
	}
	return files, nil
}

func parseSophonDeleteFileProto(data []byte) (string, error) {
	var name string
	pos := 0
	for pos < len(data) {
		fieldNum, wireType, n, err := readProtoTag(data[pos:])
		if err != nil {
			return "", fmt.Errorf("delete file tag at %d: %w", pos, err)
		}
		pos += n

		if fieldNum == 1 && wireType == 2 {
			b, consumed, err := readProtoBytes(data[pos:])
			if err != nil {
				return "", err
			}
			pos += consumed
			name = string(b)
			continue
		}

		skipped, err := skipProtoField(data[pos:], wireType)
		if err != nil {
			return "", fmt.Errorf("skip delete file field %d: %w", fieldNum, err)
		}
		pos += skipped
	}
	return name, nil
}
