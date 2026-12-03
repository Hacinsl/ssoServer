package config

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"sync"

	ssoapi "github.com/Hacinsl/ssoAPI"
	"github.com/google/uuid"
)

// 运行时用户列表
type User struct {
	Uuid    uuid.UUID
	Passkey ssoapi.KeyStore
	Tgc     string
}

// 持久化用户列表，敏感信息加密
type diskUser struct {
	Uuid    uuid.UUID `json:"uuid"`
	Passkey string    `json:"passkey"` // 密文（base64），空值表示未设置
	Tgc     string    `json:"tgc"`     // 密文（base64），空值表示未设置
}

var key = []byte("\xe6\xee\x86\x4c\xd4\xce\x01\xb2\x98\x3e\xcb\x85\x21\x68\x51\x19\xa4\xf3\xa9\xb7\x1b\x0e\xc8\xcc\x59\x4f\xfb\x9c\xd9\xcd\x01\xff")

// encryptField 加密单个字段的明文；空值保持空值，避免落盘出现无意义的密文。
func encryptField(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	block, err := aes.NewCipher(key) // key 长度必须是 16/24/32
	if err != nil {
		return "", err
	}
	g, err := cipher.NewGCM(block) // NonceSize=12, TagSize=16
	if err != nil {
		return "", err
	}
	nonce := make([]byte, g.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	// Seal 把 nonce 拼在密文前面，省事
	out := g.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(out), nil
}

// decryptField 是 encryptField 的逆操作；被篡改会报错。
func decryptField(cipherB64 string) (string, error) {
	if cipherB64 == "" {
		return "", nil
	}
	data, err := base64.StdEncoding.DecodeString(cipherB64)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	g, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(data) < g.NonceSize() {
		return "", fmt.Errorf("数据太短")
	}
	nonce, ct := data[:g.NonceSize()], data[g.NonceSize():]
	plain, err := g.Open(nil, nonce, ct, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// 将运行时用户列表转换为持久化用户列表
func (u User) toDisk() (diskUser, error) {
	raw, err := json.Marshal(u.Passkey)
	if err != nil {
		return diskUser{}, err
	}
	passkey, err := encryptField(string(raw))
	if err != nil {
		return diskUser{}, err
	}
	tgc, err := encryptField(u.Tgc)
	if err != nil {
		return diskUser{}, err
	}
	return diskUser{Uuid: u.Uuid, Passkey: passkey, Tgc: tgc}, nil
}

// 将持久化用户列表转换为运行时用户列表
func (d diskUser) toUser() (User, error) {
	raw, err := decryptField(d.Passkey)
	if err != nil {
		return User{}, fmt.Errorf("解密 passkey (uuid %s) 失败: %w", d.Uuid, err)
	}
	u := User{Uuid: d.Uuid}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &u.Passkey); err != nil {
			return User{}, fmt.Errorf("解析 passkey (uuid %s) 失败: %w", d.Uuid, err)
		}
	}
	tgc, err := decryptField(d.Tgc)
	if err != nil {
		return User{}, fmt.Errorf("解密 tgc (uuid %s) 失败: %w", d.Uuid, err)
	}
	u.Tgc = tgc
	return u, nil
}

// Store 是用户的并发安全容器。
//
// 内存状态只能经这里的方法访问，对外一律返回值拷贝；User 内没有引用类型字段，
// 结构体赋值即等价于深拷贝。
type Store struct {
	mu    sync.RWMutex
	users []User
	ver   uint64 // 每次变更 +1，落盘时用来判断快照是否已被更新的快照取代

	writeMu sync.Mutex // 写磁盘锁
	written uint64     // 已落盘的快照版本

	locksMu sync.Mutex
	locks   map[uuid.UUID]*sync.Mutex // 用户状态锁，单用户所有事务串行
}

// Users 是全局用户存储，由 init 用磁盘配置填充。
var Users = &Store{locks: make(map[uuid.UUID]*sync.Mutex)}

// Load 用磁盘中的用户列表初始化存储，只应在启动时调用一次。
func (s *Store) load(users []User) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users = append([]User(nil), users...)
	s.ver++
}

// Snapshot 返回用户列表的拷贝及版本号。
func (s *Store) snapshot() ([]User, uint64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]User(nil), s.users...), s.ver
}

// Get 返回指定用户的拷贝，第二个返回值表示是否存在。
func (s *Store) Get(id uuid.UUID) (User, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.users {
		if s.users[i].Uuid == id {
			return s.users[i], true
		}
	}
	return User{}, false
}

// FindByUsername 按账号名查找用户，第二个返回值表示是否存在。
func (s *Store) FindByUsername(name string) (User, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.users {
		if s.users[i].Passkey.Username == name {
			return s.users[i], true
		}
	}
	return User{}, false
}

// Upsert 按 Passkey.Username 判重并写入，判重与插入在同一把写锁内完成，
// 避免并发注册时出现两个同名用户。第二个返回值表示是否新建。
func (s *Store) Upsert(passkey ssoapi.KeyStore) (User, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.users {
		if s.users[i].Passkey.Username == passkey.Username {
			s.users[i].Passkey = passkey
			s.ver++
			return s.users[i], false
		}
	}
	u := User{Uuid: uuid.New(), Passkey: passkey}
	s.users = append(s.users, u)
	s.ver++
	return u, true
}

// Update 在写锁内就地修改指定用户，返回是否找到。
func (s *Store) Update(id uuid.UUID, fn func(*User)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.users {
		if s.users[i].Uuid == id {
			fn(&s.users[i])
			s.ver++
			return true
		}
	}
	return false
}

// LockUser 独占某个用户，返回解锁函数，调用方必须 defer 执行。
func (s *Store) LockUser(id uuid.UUID) func() {
	s.locksMu.Lock()
	m, ok := s.locks[id]
	if !ok {
		m = &sync.Mutex{}
		s.locks[id] = m
	}
	s.locksMu.Unlock()
	m.Lock()
	return m.Unlock
}

// Persist 用最新快照调用 write 落盘。
func (s *Store) persist(write func([]User) error) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	users, ver := s.snapshot()
	if ver <= s.written {
		return nil
	}
	if err := write(users); err != nil {
		return err
	}
	s.written = ver
	return nil
}
