// Package all registers all built-in messaging platform drivers with
// internal/source. Import it for side effects (or call Register) from entry
// points such as pipeline and cli.
package all

import (
	"sync"

	_ "github.com/soundadam/chatvault/internal/parse/qq"
	"github.com/soundadam/chatvault/internal/qq"
	"github.com/soundadam/chatvault/internal/source"
	"github.com/soundadam/chatvault/internal/wechat"
	"github.com/soundadam/chatvault/internal/wechat/datcodec"
)

var (
	once         sync.Once
	WeChatDriver *wechat.Driver
	QQDriver     *qq.Driver
)

func init() { Register() }

// Register ensures the built-in platform drivers are registered in source.
func Register() {
	once.Do(func() {
		WeChatDriver = wechat.NewDriver(func(a wechat.Account) wechat.AssetDecoder {
			return datcodec.New(a)
		})
		QQDriver = qq.NewDriver()
		source.Register(WeChatDriver)
		source.Register(QQDriver)
	})
}
