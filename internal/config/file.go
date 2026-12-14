package config

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/joho/godotenv"
)

var (
	errReadConfig = errors.New("cannot read configuration file; check its path and read permissions and use a regular file")
	errPlacement  = errors.New("keep configuration files outside FREEFSM_UPLOAD_DIR and FREEFSM_STATE_DIR; check paths and permissions")
)

type configFile struct {
	path string
	info os.FileInfo
}

func loadEnvFile(path string, optional bool) (*configFile, error) {
	// Do not block on a FIFO. Inspect and parse the same open file.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		if optional && errors.Is(err, os.ErrNotExist) {
			if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
				return nil, nil
			}
		}
		return nil, errReadConfig
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errReadConfig
	}
	if info.Mode().Perm() & ^os.FileMode(0640) != 0 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return nil, errors.New("restrict configuration file permissions to 0600 or 0640 with a trusted service group")
	}
	stat := info.Sys().(*syscall.Stat_t)
	if stat.Uid != 0 && int(stat.Uid) != os.Geteuid() {
		return nil, errors.New("use a configuration file owned by root or the account running FreeFSM")
	}
	if err := validateConfigGroup(info.Mode(), int(stat.Gid)); err != nil {
		return nil, err
	}
	if stat.Nlink != 1 {
		// A hard link could place this inode in the upload tree.
		return nil, errors.New("use a separate restricted configuration file without hard links")
	}
	values, err := godotenv.Parse(f)
	if err != nil {
		return nil, errors.New("invalid configuration file syntax; check assignments and quoting")
	}
	for key, value := range values {
		if _, present := os.LookupEnv(key); !present {
			if err := os.Setenv(key, value); err != nil {
				return nil, errors.New("invalid configuration file assignment; check variable names and values")
			}
		}
	}
	return &configFile{path: path, info: info}, nil
}

func validateConfigGroup(mode os.FileMode, gid int) error {
	if mode.Perm()&0040 == 0 || gid == os.Getegid() {
		return nil
	}
	return errors.New("use mode 0600 or assign the file to the effective service group; run maintenance as the service user and group")
}

func validateConfigPlacement(files []configFile, roots ...string) error {
	if len(files) == 0 {
		return nil
	}
	var existingRoots []os.FileInfo
	for _, root := range roots {
		// Other consumers use both the supplied path and filepath.Abs(root),
		// which cleans ".." before following symlinks.
		clean, err := filepath.Abs(root)
		if err != nil {
			return errPlacement
		}
		for _, name := range []string{root, clean} {
			info, err := os.Stat(name)
			if errors.Is(err, os.ErrNotExist) {
				continue // A not-yet-created root cannot contain an existing file.
			}
			if err != nil {
				return errPlacement
			}
			existingRoots = append(existingRoots, info)
		}
	}
	for _, file := range files {
		if err := checkConfigPath(file, existingRoots); err != nil {
			return err
		}
	}
	return nil
}

// Inspect each component before following the next link or "..". The final
// pathname alone cannot show an intermediate dependency on a managed tree.
func checkConfigPath(file configFile, roots []os.FileInfo) error {
	pending := file.path
	if !filepath.IsAbs(pending) {
		wd, err := os.Getwd()
		if err != nil {
			return errPlacement
		}
		pending = wd + "/" + pending
	}
	current := "/"
	rootInfo, err := os.Stat(current)
	if err != nil || containsFile(roots, rootInfo) {
		return errPlacement
	}
	for hops := 0; pending != ""; {
		var component string
		component, pending, _ = strings.Cut(pending, "/")
		if component == "" || component == "." {
			continue
		}
		next := filepath.Join(current, component)
		info, err := os.Lstat(next)
		if err != nil || containsFile(roots, info) {
			return errPlacement
		}
		if info.Mode()&os.ModeSymlink == 0 {
			current = next
			continue
		}
		target, err := os.Readlink(next)
		hops++
		if err != nil || hops > 255 { // Also bound resolution if links change during validation.
			return errPlacement
		}
		if filepath.IsAbs(target) {
			current = "/"
		}
		pending = target + "/" + pending
	}
	info, err := os.Stat(current)
	if err != nil || !os.SameFile(info, file.info) {
		return errPlacement
	}
	return nil
}

func containsFile(files []os.FileInfo, candidate os.FileInfo) bool {
	return slices.ContainsFunc(files, func(info os.FileInfo) bool { return os.SameFile(info, candidate) })
}
