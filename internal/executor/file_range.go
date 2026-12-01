package executor

import (
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"time"

	"github.com/pkg/sftp"
)

// TargetFileInfo is a bounded stat result for ranged file transfer.
type TargetFileInfo struct {
	Name    string
	Size    int64
	IsDir   bool
	ModTime time.Time
	Mode    os.FileMode
}

// FileRanger reads and writes a target file by absolute path and byte offset.
// Implementations must not load the whole file into memory.
type FileRanger interface {
	StatTarget(path string) (TargetFileInfo, error)
	ListTarget(path string) ([]TargetFileInfo, error)
	ReadTargetAt(path string, offset int64, p []byte) (int, error)
	WriteTargetAt(path string, offset int64, p []byte, truncate bool) (int, error)
	MkdirTarget(path string) error
	RemoveTarget(path string) error
	RenameTarget(oldPath, newPath string) error
}

// RootedFileRanger validates a file desk path on the remote server. Lexical
// joining alone cannot confine SFTP operations when directories contain links.
type RootedFileRanger interface {
	FileRanger
	CanonicalTargetPath(target string) (string, error)
	ResolveTargetWithin(root, rel string, allowMissingLeaf bool) (string, error)
}

func (s *SSHExecutor) CanonicalTargetPath(target string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.rangedSFTP()
	if err != nil {
		return "", err
	}
	return c.RealPath(target)
}

func (s *SFTPExecutor) CanonicalTargetPath(target string) (string, error) {
	return sftpOperation(s, func(c *sftp.Client) (string, error) { return c.RealPath(target) })
}

func (s *SSHExecutor) ResolveTargetWithin(root, rel string, allowMissingLeaf bool) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.rangedSFTP()
	if err != nil {
		return "", err
	}
	return resolveSFTPWithin(c, root, rel, allowMissingLeaf)
}

func (s *SFTPExecutor) ResolveTargetWithin(root, rel string, allowMissingLeaf bool) (string, error) {
	return sftpOperation(s, func(c *sftp.Client) (string, error) {
		return resolveSFTPWithin(c, root, rel, allowMissingLeaf)
	})
}

func resolveSFTPWithin(c *sftp.Client, root, rel string, allowMissingLeaf bool) (string, error) {
	root = path.Clean(root)
	if !path.IsAbs(root) || (rel != "" && (path.IsAbs(rel) || path.Clean(rel) == ".." || strings.HasPrefix(path.Clean(rel), "../") || strings.Contains(rel, "\\"))) {
		return "", fmt.Errorf("文件服务路径越界")
	}
	actual, err := c.RealPath(root)
	if err != nil {
		return "", err
	}
	if path.Clean(actual) != root {
		return "", fmt.Errorf("共享根目录已经改变，请重新启动文件服务")
	}
	if rel == "" {
		return root, nil
	}
	parts := strings.Split(path.Clean(rel), "/")
	current := root
	for i, part := range parts {
		current = path.Join(current, part)
		info, err := c.Lstat(current)
		if err != nil {
			if allowMissingLeaf && i == len(parts)-1 && os.IsNotExist(err) {
				return current, nil
			}
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("文件服务不访问符号链接")
		}
		if i < len(parts)-1 && !info.IsDir() {
			return "", fmt.Errorf("路径父级不是目录")
		}
	}
	return current, nil
}

func targetInfo(info os.FileInfo) TargetFileInfo {
	if info == nil {
		return TargetFileInfo{}
	}
	return TargetFileInfo{Name: info.Name(), Size: info.Size(), IsDir: info.IsDir(), ModTime: info.ModTime(), Mode: info.Mode()}
}

func (s *SSHExecutor) StatTarget(path string) (TargetFileInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.rangedSFTP()
	if err != nil {
		return TargetFileInfo{}, err
	}
	info, err := c.Stat(path)
	if err != nil {
		return TargetFileInfo{}, err
	}
	return targetInfo(info), nil
}

func (s *SSHExecutor) ListTarget(path string) ([]TargetFileInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.rangedSFTP()
	if err != nil {
		return nil, err
	}
	return listSFTP(c, path)
}

func (s *SSHExecutor) ReadTargetAt(path string, offset int64, p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.rangedSFTP()
	if err != nil {
		return 0, err
	}
	return readSFTPAt(c, path, offset, p)
}

func (s *SSHExecutor) WriteTargetAt(path string, offset int64, p []byte, truncate bool) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.rangedSFTP()
	if err != nil {
		return 0, err
	}
	return writeSFTPAt(c, path, offset, p, truncate)
}

func (s *SSHExecutor) MkdirTarget(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.rangedSFTP()
	if err != nil {
		return err
	}
	return c.Mkdir(path)
}

func (s *SSHExecutor) RemoveTarget(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.rangedSFTP()
	if err != nil {
		return err
	}
	budget := fileServeRemoveBudget
	return removeSFTPTree(c, path, 0, &budget)
}

func (s *SSHExecutor) RenameTarget(oldPath, newPath string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.rangedSFTP()
	if err != nil {
		return err
	}
	return c.Rename(oldPath, newPath)
}

func (s *SSHExecutor) rangedSFTP() (*sftp.Client, error) {
	if err := s.ensureSFTP(); err != nil {
		return nil, err
	}
	if s.sftpClient == nil {
		return nil, fmt.Errorf("没有 SFTP，不能按区间读写")
	}
	return s.sftpClient, nil
}

func (s *SFTPExecutor) StatTarget(path string) (TargetFileInfo, error) {
	return sftpOperation(s, func(c *sftp.Client) (TargetFileInfo, error) {
		info, err := c.Stat(path)
		if err != nil {
			return TargetFileInfo{}, err
		}
		return targetInfo(info), nil
	})
}

func (s *SFTPExecutor) ListTarget(path string) ([]TargetFileInfo, error) {
	return sftpOperation(s, func(c *sftp.Client) ([]TargetFileInfo, error) {
		return listSFTP(c, path)
	})
}

func (s *SFTPExecutor) ReadTargetAt(path string, offset int64, p []byte) (int, error) {
	return sftpOperation(s, func(c *sftp.Client) (int, error) {
		return readSFTPAt(c, path, offset, p)
	})
}

func (s *SFTPExecutor) WriteTargetAt(path string, offset int64, p []byte, truncate bool) (int, error) {
	return sftpOperation(s, func(c *sftp.Client) (int, error) {
		return writeSFTPAt(c, path, offset, p, truncate)
	})
}

func (s *SFTPExecutor) MkdirTarget(path string) error {
	_, err := sftpOperation(s, func(c *sftp.Client) (int, error) {
		return 0, c.Mkdir(path)
	})
	return err
}

func (s *SFTPExecutor) RemoveTarget(path string) error {
	_, err := sftpOperation(s, func(c *sftp.Client) (int, error) {
		budget := fileServeRemoveBudget
		return 0, removeSFTPTree(c, path, 0, &budget)
	})
	return err
}

func (s *SFTPExecutor) RenameTarget(oldPath, newPath string) error {
	_, err := sftpOperation(s, func(c *sftp.Client) (int, error) {
		return 0, c.Rename(oldPath, newPath)
	})
	return err
}

const fileServeRemoveBudget = 5000

func removeSFTPTree(c *sftp.Client, target string, depth int, budget *int) error {
	if depth > 40 {
		return fmt.Errorf("目录层级过深")
	}
	*budget--
	if *budget < 0 {
		return fmt.Errorf("一次最多删除 5000 个条目")
	}
	info, err := c.Lstat(target)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return c.Remove(target)
	}
	entries, err := c.ReadDir(target)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\") {
			continue
		}
		if err := removeSFTPTree(c, path.Join(target, name), depth+1, budget); err != nil {
			return err
		}
	}
	return c.RemoveDirectory(target)
}

func listSFTP(c *sftp.Client, path string) ([]TargetFileInfo, error) {
	entries, err := c.ReadDir(path)
	if err != nil {
		return nil, err
	}
	out := make([]TargetFileInfo, 0, len(entries))
	for _, entry := range entries {
		out = append(out, targetInfo(entry))
	}
	return out, nil
}

func readSFTPAt(c *sftp.Client, path string, offset int64, p []byte) (int, error) {
	f, err := c.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return f.ReadAt(p, offset)
}

func writeSFTPAt(c *sftp.Client, path string, offset int64, p []byte, truncate bool) (int, error) {
	f, err := c.OpenFile(path, os.O_WRONLY|os.O_CREATE)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	if truncate {
		if err := f.Truncate(0); err != nil {
			return 0, err
		}
	}
	if len(p) == 0 {
		return 0, nil
	}
	n, err := f.WriteAt(p, offset)
	if err == io.EOF {
		err = nil
	}
	return n, err
}
