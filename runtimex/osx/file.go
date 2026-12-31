package osx

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// IsExist 判断文件或文件夹是否存在
func IsExist(path string) bool {
	_, err := os.Stat(path)
	if err == nil || os.IsExist(err) {
		return true
	}
	return false
}

// IsDir 判断是否为目录
func IsDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// IsFile 判断是否为普通文件
func IsFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// MoveFile 移动或重命名文件
func MoveFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	return os.Rename(src, dst)
}

// EnsureDir 确保目录存在
func EnsureDir(path string) error {
	if IsDir(path) {
		return nil
	}
	return os.MkdirAll(path, 0755)
}

// IsEmptyDir 判断目录是否为空
func IsEmptyDir(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	_, err = file.Readdirnames(1)
	if err == io.EOF {
		return true
	}
	return false
}

func SafeFS(name string) fs.FS {
	f, e := os.OpenRoot(name)
	if e != nil {
		return MapFS{}
	}
	return f.FS()
}
