package installer

import (
	"archive/tar"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/klauspost/compress/zstd"
)

const (
	AppName          = "Jvideo"
	AppID            = "dev.deepfry.jvideo"
	ExeName          = "Jvideo.exe"
	UninstallExeName = "Uninstall.exe"
	Publisher        = "deepfry666"

	payloadMagic = "JVINST01"
	footerSize   = 8 + 8 + 8 // payloadLen + metaLen + magic
)

// ErrNoPayload indicates the executable does not carry an embedded installer
// payload (for example, an installed Uninstall.exe stub or a dev preview).
var ErrNoPayload = errors.New("未找到内嵌的安装数据包")

// Metadata describes the packaged Jvideo release embedded at the tail of the
// Windows installer executable.
type Metadata struct {
	Name          string `json:"name"`
	Identifier    string `json:"identifier"`
	Version       string `json:"version"`
	Arch          string `json:"arch"`
	ExeName       string `json:"exeName"`
	Publisher     string `json:"publisher"`
	FileCount     int    `json:"fileCount"`
	InstalledSize int64  `json:"installedSize"`
}

// PackPayload archives every file in stageDir (skipping existing setup or
// uninstaller executables) into a zstd-compressed tar stream.
func PackPayload(stageDir string, meta Metadata) ([]byte, Metadata, error) {
	if meta.Name == "" {
		meta.Name = AppName
	}
	if meta.Identifier == "" {
		meta.Identifier = AppID
	}
	if meta.ExeName == "" {
		meta.ExeName = ExeName
	}
	if meta.Publisher == "" {
		meta.Publisher = Publisher
	}

	var buf bytes.Buffer
	zw, err := zstd.NewWriter(&buf, zstd.WithEncoderLevel(zstd.SpeedBetterCompression))
	if err != nil {
		return nil, meta, fmt.Errorf("init zstd encoder: %w", err)
	}
	tw := tar.NewWriter(zw)

	var fileCount int
	var installedSize int64

	err = filepath.WalkDir(stageDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == stageDir {
			return nil
		}
		rel, err := filepath.Rel(stageDir, p)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		baseLower := strings.ToLower(d.Name())
		if !d.IsDir() {
			if strings.Contains(baseLower, "-setup-") && strings.HasSuffix(baseLower, ".exe") {
				return nil
			}
			if baseLower == strings.ToLower(UninstallExeName) || baseLower == installedFileList {
				return nil
			}
		}

		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			hdr := &tar.Header{
				Name:     relSlash + "/",
				Mode:     0o755,
				Typeflag: tar.TypeDir,
				ModTime:  info.ModTime(),
			}
			return tw.WriteHeader(hdr)
		}
		if !info.Mode().IsRegular() {
			return nil
		}

		hdr := &tar.Header{
			Name:     relSlash,
			Mode:     int64(info.Mode().Perm()),
			Size:     info.Size(),
			Typeflag: tar.TypeReg,
			ModTime:  info.ModTime(),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		n, copyErr := io.Copy(tw, f)
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		fileCount++
		installedSize += n
		return nil
	})
	if err != nil {
		_ = tw.Close()
		_ = zw.Close()
		return nil, meta, err
	}
	if err := tw.Close(); err != nil {
		_ = zw.Close()
		return nil, meta, err
	}
	if err := zw.Close(); err != nil {
		return nil, meta, err
	}
	if fileCount == 0 {
		return nil, meta, fmt.Errorf("stage directory %s has no files to package", stageDir)
	}
	meta.FileCount = fileCount
	meta.InstalledSize = installedSize
	return buf.Bytes(), meta, nil
}

// AppendBundle writes stubPath followed by payloadBytes, JSON metadata, and a
// fixed 24-byte trailer to outPath.
func AppendBundle(stubPath, outPath string, payloadBytes []byte, meta Metadata) error {
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}

	tmpPath := outPath + ".tmp"
	dst, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		_ = dst.Close()
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	src, err := os.Open(stubPath)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	_ = src.Close()
	if err != nil {
		return err
	}
	if _, err := dst.Write(payloadBytes); err != nil {
		return err
	}
	if _, err := dst.Write(metaBytes); err != nil {
		return err
	}
	var footer [footerSize]byte
	binary.LittleEndian.PutUint64(footer[0:8], uint64(len(payloadBytes)))
	binary.LittleEndian.PutUint64(footer[8:16], uint64(len(metaBytes)))
	copy(footer[16:24], payloadMagic)
	if _, err := dst.Write(footer[:]); err != nil {
		return err
	}
	if err := dst.Close(); err != nil {
		return err
	}
	cleanup = false
	return os.Rename(tmpPath, outPath)
}

// Bundle represents an opened self-extracting installer executable.
type Bundle struct {
	Path          string
	StubSize      int64
	PayloadOffset int64
	PayloadSize   int64
	Meta          Metadata
}

// OpenBundle inspects exePath for an appended installer payload.
func OpenBundle(exePath string) (*Bundle, error) {
	f, err := os.Open(exePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	fileSize := st.Size()
	if fileSize < footerSize {
		return nil, ErrNoPayload
	}
	var footer [footerSize]byte
	if _, err := f.ReadAt(footer[:], fileSize-footerSize); err != nil {
		return nil, err
	}
	if string(footer[16:24]) != payloadMagic {
		return nil, ErrNoPayload
	}
	payloadLen := int64(binary.LittleEndian.Uint64(footer[0:8]))
	metaLen := int64(binary.LittleEndian.Uint64(footer[8:16]))
	if payloadLen <= 0 || metaLen <= 0 || metaLen > 1<<20 || payloadLen+metaLen+footerSize > fileSize {
		return nil, fmt.Errorf("安装包尾部元数据已损坏")
	}

	metaOffset := fileSize - footerSize - metaLen
	payloadOffset := metaOffset - payloadLen
	metaBuf := make([]byte, metaLen)
	if _, err := f.ReadAt(metaBuf, metaOffset); err != nil {
		return nil, err
	}
	var meta Metadata
	if err := json.Unmarshal(metaBuf, &meta); err != nil {
		return nil, fmt.Errorf("解析安装包信息失败: %w", err)
	}
	return &Bundle{
		Path:          exePath,
		StubSize:      payloadOffset,
		PayloadOffset: payloadOffset,
		PayloadSize:   payloadLen,
		Meta:          meta,
	}, nil
}

// CopyStubTo writes only the executable stub (excluding the compressed app
// payload) to destPath, producing a clean Uninstall.exe.
func (b *Bundle) CopyStubTo(destPath string) error {
	src, err := os.Open(b.Path)
	if err != nil {
		return err
	}
	defer src.Close()

	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return err
	}
	dst, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	_, err = io.CopyN(dst, src, b.StubSize)
	closeErr := dst.Close()
	if err != nil {
		_ = os.Remove(destPath)
		return err
	}
	return closeErr
}

// extractTo records each opened file before copying it, so interrupted
// installs also track files that were only partially written.
func (b *Bundle) extractTo(root *os.Root, onProgress func(doneBytes, totalBytes int64, relPath string), recordFile func(string) error) error {
	f, err := os.Open(b.Path)
	if err != nil {
		return err
	}
	defer f.Close()

	sr := io.NewSectionReader(f, b.PayloadOffset, b.PayloadSize)
	zr, err := zstd.NewReader(sr)
	if err != nil {
		return fmt.Errorf("无法读取压缩数据: %w", err)
	}
	defer zr.Close()

	tr := tar.NewReader(zr)
	total := b.Meta.InstalledSize
	var written int64

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("解压安装包失败: %w", err)
		}

		cleanRel := path.Clean("/" + strings.ReplaceAll(hdr.Name, "\\", "/"))
		cleanRel = strings.TrimPrefix(cleanRel, "/")
		if cleanRel == "" || cleanRel == "." {
			continue
		}
		target, err := filepath.Localize(cleanRel)
		if err != nil || strings.EqualFold(target, installedFileList) {
			return fmt.Errorf("非法安装路径: %s", hdr.Name)
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := root.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(hdr.Mode)
			if mode == 0 {
				mode = 0o644
			}
			out, err := root.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
			created := err == nil
			if errors.Is(err, fs.ErrExist) {
				out, err = root.OpenFile(target, os.O_WRONLY, mode)
			}
			if err != nil {
				return err
			}
			if err := recordFile(cleanRel); err != nil {
				_ = out.Close()
				if created {
					_ = root.Remove(target)
				}
				return err
			}
			if !created {
				if err := out.Truncate(0); err != nil {
					_ = out.Close()
					return err
				}
			}
			buf := make([]byte, 64*1024)
			for {
				n, rerr := tr.Read(buf)
				if n > 0 {
					if _, werr := out.Write(buf[:n]); werr != nil {
						_ = out.Close()
						return werr
					}
					written += int64(n)
					if onProgress != nil {
						onProgress(written, total, cleanRel)
					}
				}
				if errors.Is(rerr, io.EOF) {
					break
				}
				if rerr != nil {
					_ = out.Close()
					return rerr
				}
			}
			if err := out.Close(); err != nil {
				return err
			}
		}
	}
	return nil
}
