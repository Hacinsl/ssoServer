package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Hacinsl/ssoServer/logger"
)

// 运行时配置
type Config struct {
	LogLevel   int
	ListenPort int
	Users      []User
}

// 持久化配置，对用户信息进行加密
type diskConfig struct {
	LogLevel   int        `json:"logLevel"`
	ListenPort int        `json:"listenPort"`
	Users      []diskUser `json:"users"`
}

func Exists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

// 返回默认配置
func Default() *Config {
	return &Config{LogLevel: logger.LevelInfo, ListenPort: 8080}
}

// 获取配置，若配置文件不存在则创建空文件
func GetConfig(path string) (*Config, error) {
	ok, err := Exists(path)
	if err != nil {
		return nil, err
	}
	if !ok {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, err
		}
		if err := f.Close(); err != nil {
			return nil, err
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return Default(), nil
	}

	conf := &Config{}
	if err := decodeDisk(data, conf); err != nil {
		return nil, err
	}
	return conf, nil
}

// decodeDisk 解析持久化配置并转换为运行时配置
func decodeDisk(data []byte, conf *Config) error {
	var dc diskConfig
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&dc); err != nil {
		return err
	}
	users := make([]User, 0, len(dc.Users))
	for _, du := range dc.Users {
		u, err := du.toUser()
		if err != nil {
			return err
		}
		users = append(users, u)
	}
	conf.LogLevel = dc.LogLevel
	conf.ListenPort = dc.ListenPort
	conf.Users = users
	return nil
}

// toDisk 将运行时配置转换为持久化配置
func (c *Config) toDisk() (*diskConfig, error) {
	users := make([]diskUser, 0, len(c.Users))
	for _, u := range c.Users {
		du, err := u.toDisk()
		if err != nil {
			return nil, fmt.Errorf("加密用户 %q 失败: %w", u.Passkey.Username, err)
		}
		users = append(users, du)
	}
	return &diskConfig{
		LogLevel:   c.LogLevel,
		ListenPort: c.ListenPort,
		Users:      users,
	}, nil
}

// 将组装完成的运行时配置持久化
func writeConfig(path string, conf *Config) error {
	dc, err := conf.toDisk()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	data, err := json.MarshalIndent(dc, "", "  ")
	if err != nil {
		tmp.Close()
		return err
	}
	data = append(data, '\n')
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// Update 组装当前的运行时配置并持久化
func (c *Config) Update() {
	err := Users.persist(func(users []User) error {
		return writeConfig(FileName, &Config{
			LogLevel:   c.LogLevel,
			ListenPort: c.ListenPort,
			Users:      users,
		})
	})
	if err != nil {
		logger.Error("Failed to write config %q: %v.", FileName, err)
	}
}

// 持有运行时配置，但用户列表由并发安全的 Users 独占
var C *Config

const FileName = ".config"

func init() {
	var err error
	C, err = GetConfig(FileName)
	if err != nil {
		// 读不到配置直接停止初始化，让主函数判定 C 为 nil 并退出。
		logger.Error("Failed to load config %q: %v.", FileName, err)
		return
	}

	Users.load(C.Users)
	// 用户列表从此由 Users 独占管理，Config 里不再保留第二份会被并发改动的副本。
	C.Users = nil
}
