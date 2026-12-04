package config

import (
	"errors"
	"os"
	"syscall"
)

type Web struct {
	Bind     string `yaml:"bind"`
	Port     int    `yaml:"port"`
	Host     string `yaml:"host,omitempty"`
	Password string `yaml:"password,omitempty"`
}

func CheckPrivateConfigFile(path string) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	return checkPrivateConfigMode(st)
}

func checkPrivateConfigMode(st os.FileInfo) error {
	if !st.Mode().IsRegular() || st.Mode().Perm()&0o077 != 0 {
		return errors.New("config containing web.password must be a private regular file (chmod 600)")
	}
	return nil
}

func savePrivateConfig(path string, data []byte) (err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if err := checkPrivateConfigMode(st); err != nil {
		return err
	}
	if err := f.Truncate(0); err != nil {
		return err
	}
	_, err = f.Write(data)
	return err
}
