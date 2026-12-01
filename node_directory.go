package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// 节点目录：后台先建节点、发令牌，agent 才能上线。
//
// 和「agent 自注册」的区别：自注册时任何知道共享令牌的人都能塞一个节点进来。
// 有了目录，节点必须是管理员建过的，令牌可以单独吊销、单独重置，禁用立刻生效。
//
// 令牌只在这两处出现：创建/重置时返回一次明文，落盘只有 sha256。即使 nodes.json
// 泄露，也拿不到能用的令牌。
type nodeRecord struct {
	ID        string `json:"id"`
	Name      string `json:"name,omitempty"`
	TokenHash string `json:"tokenHash"`
	Pool      string `json:"pool,omitempty"`
	Enabled   bool   `json:"enabled"`
	// RateLimit 是每秒请求上限；0 表示沿用全局 --node-rate-limit。
	RateLimit int    `json:"rateLimit,omitempty"`
	Note      string `json:"note,omitempty"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

type nodeDirectory struct {
	mu      sync.Mutex
	path    string
	records map[string]*nodeRecord
}

func newNodeDirectory(path string) *nodeDirectory {
	return &nodeDirectory{path: path, records: make(map[string]*nodeRecord)}
}

func (d *nodeDirectory) load() error {
	if d.path == "" {
		return nil
	}
	payload, err := os.ReadFile(d.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var records []nodeRecord
	if err := json.Unmarshal(payload, &records); err != nil {
		return fmt.Errorf("节点目录解析失败: %w", err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for index := range records {
		record := records[index]
		d.records[record.ID] = &record
	}
	return nil
}

func (d *nodeDirectory) saveLocked() error {
	if d.path == "" {
		return nil
	}
	records := make([]nodeRecord, 0, len(d.records))
	for _, record := range d.records {
		records = append(records, *record)
	}
	sort.Slice(records, func(i, j int) bool { return records[i].ID < records[j].ID })

	if err := os.MkdirAll(filepath.Dir(d.path), 0o700); err != nil {
		return err
	}
	payload, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return err
	}
	// 只存哈希，但仍然按敏感文件权限落盘。
	return os.WriteFile(d.path, payload, 0o600)
}

func hashNodeToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func newNodeToken() string {
	return randomID() + randomID()
}

// Create 新建节点并返回一次性明文令牌。
func (d *nodeDirectory) Create(id, name, pool string) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", errors.New("节点 ID 不能为空")
	}
	if len(id) > 64 {
		return "", errors.New("节点 ID 过长")
	}
	if strings.ContainsAny(id, " \t\r\n,/:") {
		return "", errors.New("节点 ID 不能包含空白、逗号、斜杠或冒号")
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	if _, exists := d.records[id]; exists {
		return "", errors.New("该节点 ID 已存在")
	}

	token := newNodeToken()
	now := time.Now().Format("2006-01-02 15:04:05")
	d.records[id] = &nodeRecord{
		ID:        id,
		Name:      strings.TrimSpace(name),
		Pool:      strings.TrimSpace(pool),
		TokenHash: hashNodeToken(token),
		Enabled:   true,
		CreatedAt: now,
	}
	if err := d.saveLocked(); err != nil {
		delete(d.records, id)
		return "", err
	}
	return token, nil
}

// Rotate 重置令牌，旧令牌立刻失效。
func (d *nodeDirectory) Rotate(id string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	record, ok := d.records[id]
	if !ok {
		return "", errors.New("节点不存在")
	}
	token := newNodeToken()
	record.TokenHash = hashNodeToken(token)
	record.UpdatedAt = time.Now().Format("2006-01-02 15:04:05")
	if err := d.saveLocked(); err != nil {
		return "", err
	}
	return token, nil
}

type nodeUpdate struct {
	Name      *string `json:"name"`
	Pool      *string `json:"pool"`
	Enabled   *bool   `json:"enabled"`
	RateLimit *int    `json:"rateLimit"`
	Note      *string `json:"note"`
}

func (d *nodeDirectory) Update(id string, update nodeUpdate) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	record, ok := d.records[id]
	if !ok {
		return errors.New("节点不存在")
	}
	if update.Name != nil {
		record.Name = strings.TrimSpace(*update.Name)
	}
	if update.Pool != nil {
		record.Pool = strings.TrimSpace(*update.Pool)
	}
	if update.Enabled != nil {
		record.Enabled = *update.Enabled
	}
	if update.RateLimit != nil {
		if *update.RateLimit < 0 || *update.RateLimit > 1000 {
			return errors.New("每秒上限应在 0 到 1000 之间")
		}
		record.RateLimit = *update.RateLimit
	}
	if update.Note != nil {
		record.Note = strings.TrimSpace(*update.Note)
	}
	record.UpdatedAt = time.Now().Format("2006-01-02 15:04:05")
	return d.saveLocked()
}

func (d *nodeDirectory) Delete(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.records[id]; !ok {
		return errors.New("节点不存在")
	}
	delete(d.records, id)
	return d.saveLocked()
}

// Authenticate 校验节点是否允许上线以及令牌是否匹配。
func (d *nodeDirectory) Authenticate(id, token string) (*nodeRecord, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	record, ok := d.records[id]
	if !ok {
		return nil, errors.New("节点未在后台登记")
	}
	if !record.Enabled {
		return nil, errors.New("节点已被禁用")
	}
	if subtle.ConstantTimeCompare([]byte(hashNodeToken(token)), []byte(record.TokenHash)) != 1 {
		return nil, errors.New("节点令牌不正确")
	}
	copied := *record
	return &copied, nil
}

func (d *nodeDirectory) Get(id string) *nodeRecord {
	d.mu.Lock()
	defer d.mu.Unlock()
	record, ok := d.records[id]
	if !ok {
		return nil
	}
	copied := *record
	return &copied
}

// PublicList 返回不含令牌哈希的列表。
func (d *nodeDirectory) PublicList() []nodeRecord {
	d.mu.Lock()
	defer d.mu.Unlock()
	items := make([]nodeRecord, 0, len(d.records))
	for _, record := range d.records {
		copied := *record
		copied.TokenHash = ""
		items = append(items, copied)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return items
}
