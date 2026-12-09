package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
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
// 存储从 JSON 文件换成了配置库的 nodes 表：改一条不再整文件重写，多实例也不会
// 互相覆盖。令牌只在这两处出现：创建/重置时返回一次明文，落库只有 sha256。
type nodeRecord struct {
	ID        string `json:"id"`
	Name      string `json:"name,omitempty"`
	TokenHash string `json:"tokenHash"`
	Pool      string `json:"pool,omitempty"`
	Enabled   bool   `json:"enabled"`
	// RateLimit 是每秒请求上限；0 表示沿用全局 --node-rate-limit。
	RateLimit int `json:"rateLimit,omitempty"`
	// Weight 是容量权重：值越大分到的并发越多。低配设备设小，高配设大。
	// 默认 100，即「标准配置」。
	Weight int `json:"weight,omitempty"`
	// MaxTasks 是该节点的并发上限；0 表示只受权重约束，不设硬上限。
	MaxTasks int `json:"maxTasks,omitempty"`
	Note      string `json:"note,omitempty"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

type nodeDirectory struct {
	mu      sync.Mutex
	config  *configStore
	records map[string]*nodeRecord
}

func newNodeDirectory(config *configStore) *nodeDirectory {
	directory := &nodeDirectory{config: config, records: make(map[string]*nodeRecord)}
	directory.load()
	return directory
}

func (d *nodeDirectory) load() {
	if d.config == nil {
		return
	}
	records := make(map[string]*nodeRecord)
	for _, record := range d.config.nodeRows() {
		item := record
		records[item.ID] = &item
	}
	d.mu.Lock()
	d.records = records
	d.mu.Unlock()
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
	if d.config == nil {
		return "", errors.New("配置库未初始化")
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	if _, exists := d.records[id]; exists {
		return "", errors.New("该节点 ID 已存在")
	}

	token := newNodeToken()
	now := time.Now().Format("2006-01-02 15:04:05")
	record := &nodeRecord{
		ID:        id,
		Name:      strings.TrimSpace(name),
		Pool:      strings.TrimSpace(pool),
		TokenHash: hashNodeToken(token),
		Enabled:   true,
		CreatedAt: now,
	}
	if err := d.config.nodeUpsert(*record); err != nil {
		return "", err
	}
	d.records[id] = record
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
	if err := d.config.nodeUpsert(*record); err != nil {
		return "", err
	}
	return token, nil
}

type nodeUpdate struct {
	Name      *string `json:"name"`
	Pool      *string `json:"pool"`
	Enabled   *bool   `json:"enabled"`
	RateLimit *int    `json:"rateLimit"`
	Weight    *int    `json:"weight"`
	MaxTasks  *int    `json:"maxTasks"`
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
	if update.Weight != nil {
		if *update.Weight < 1 || *update.Weight > 1000 {
			return errors.New("权重应在 1 到 1000 之间")
		}
		record.Weight = *update.Weight
	}
	if update.MaxTasks != nil {
		if *update.MaxTasks < 0 || *update.MaxTasks > 4096 {
			return errors.New("并发上限应在 0 到 4096 之间，0 表示不限")
		}
		record.MaxTasks = *update.MaxTasks
	}
	if update.Note != nil {
		record.Note = strings.TrimSpace(*update.Note)
	}
	record.UpdatedAt = time.Now().Format("2006-01-02 15:04:05")
	return d.config.nodeUpsert(*record)
}

func (d *nodeDirectory) Delete(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.records[id]; !ok {
		return errors.New("节点不存在")
	}
	if _, err := d.config.nodeDelete(id); err != nil {
		return err
	}
	delete(d.records, id)
	return nil
}

// Authenticate 校验节点令牌是否匹配。
//
// 这里**不**判断启用状态。禁用是调度层面的意思（不派任务、不进选路），
// 不是身份层面的：在这一步返回「节点已被禁用」会让 agent 的每次心跳和每次
// 隧道重连都拿到 401，而重试并不能让它变好，于是一直重试下去。
// 实测一台被禁用的节点每天产生 2600 行 401，把 nginx 访问日志刷满。
// 禁用状态由 applyNodeLimits 同步到 node.Disabled，调度时直接跳过。
func (d *nodeDirectory) Authenticate(id, token string) (*nodeRecord, error) {
	d.mu.Lock()
	record, ok := d.records[id]
	var copied nodeRecord
	if ok {
		copied = *record
	}
	d.mu.Unlock()

	if !ok {
		return nil, errors.New("节点未在后台登记")
	}
	if subtle.ConstantTimeCompare([]byte(hashNodeToken(token)), []byte(copied.TokenHash)) != 1 {
		return nil, errors.New("节点令牌不正确")
	}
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
