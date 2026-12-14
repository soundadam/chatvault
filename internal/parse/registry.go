package parse

import (
	"fmt"
	"sync"
)

// PlatformParser turns one platform's stored Layer 1 message into a derived
// Result and identifies recall revisions for that platform.
type PlatformParser interface {
	Version() int
	Parse(typ, subtype int64, raw []byte, group bool) Result
	IsRecallRevision(typ, subtype int64, raw []byte) bool
}

var (
	registryMu sync.RWMutex
	registry   = map[string]PlatformParser{
		"wechat": wechatParser{},
	}
)

// Register registers a parser for platform (such as "qq").
func Register(platform string, p PlatformParser) {
	registryMu.Lock()
	defer registryMu.Unlock()
	registry[platform] = p
}

// For returns the parser registered for platform, or a fallback parser whose
// version is 0 (so registering a real parser later automatically reparses).
func For(platform string) PlatformParser {
	registryMu.RLock()
	defer registryMu.RUnlock()
	if platform == "" {
		platform = "wechat"
	}
	if p, ok := registry[platform]; ok {
		return p
	}
	return fallbackParser{}
}

// PlatformVersion returns the current parser version for platform.
func PlatformVersion(platform string) int {
	return For(platform).Version()
}

// Versions returns a snapshot of all registered platform parser versions.
func Versions() map[string]int {
	registryMu.RLock()
	defer registryMu.RUnlock()
	out := make(map[string]int, len(registry))
	for k, p := range registry {
		out[k] = p.Version()
	}
	return out
}

type wechatParser struct{}

func (wechatParser) Version() int { return Version }

func (wechatParser) Parse(typ, subtype int64, raw []byte, group bool) Result {
	return Message(typ, subtype, raw, group)
}

func (wechatParser) IsRecallRevision(typ, _ int64, _ []byte) bool {
	return typ == 10000
}

type fallbackParser struct{}

func (fallbackParser) Version() int { return 0 }

func (fallbackParser) Parse(typ, subtype int64, _ []byte, _ bool) Result {
	return Result{Kind: "other", Text: fmt.Sprintf("[type %d/%d]", typ, subtype)}
}

func (fallbackParser) IsRecallRevision(_, _ int64, _ []byte) bool { return false }
