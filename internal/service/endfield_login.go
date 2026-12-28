//go:build windows

package service

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync"

	"github.com/egoist/mygo"
)

const (
	hgLoginURL            = "https://user.hypergryph.com/"
	hgLoginCallbackPrefix = "https://aether.local/hg-login-done"
	hgLoginWindowTitle    = "登录鹰角通行证（仅本次同步，不保存账号）"
)

// EndfieldLoginTokenFetcher opens a one-time login flow and returns a memory-only
// Hypergryph account token for immediate gacha sync.
type EndfieldLoginTokenFetcher func(ctx context.Context) (string, error)

// hgLoginCaptureScript captures the Hypergryph account token strictly in memory
// using three strategies (XHR hook, fetch hook, and account/info/hg polling) and
// relays it via a synthetic local navigation intercepted by OnWillNavigate.
// Security invariant (Mode A): NEVER log the token via console.log or write it to storage.
const hgLoginCaptureScript = `(function() {
  if (window.__aetherHGLoginCaptureInstalled) return;
  window.__aetherHGLoginCaptureInstalled = true;

  var hasSent = false;
  var pollTimer = null;

  function isAuthURL(u) {
    if (!u || typeof u !== "string") return false;
    return (
      u.indexOf("as.hypergryph.com/user/auth") !== -1 ||
      u.indexOf("token_by_phone_password") !== -1 ||
      u.indexOf("token_by_phone_code") !== -1
    );
  }

  function sendToken(token) {
    if (hasSent) return;
    if (!token || typeof token !== "string") return;
    var trimmed = token.trim();
    if (!trimmed) return;
    hasSent = true;
    if (pollTimer !== null) {
      clearInterval(pollTimer);
      pollTimer = null;
    }
    window.location.replace("https://aether.local/hg-login-done?token=" + encodeURIComponent(trimmed));
  }

  // Strategy 1: Hook XMLHttpRequest
  var origOpen = XMLHttpRequest.prototype.open;
  var origSend = XMLHttpRequest.prototype.send;
  XMLHttpRequest.prototype.open = function(method, url) {
    this.__aetherURL = typeof url === "string" ? url : (url && url.toString ? url.toString() : "");
    return origOpen.apply(this, arguments);
  };
  XMLHttpRequest.prototype.send = function() {
    var xhr = this;
    xhr.addEventListener("load", function() {
      try {
        if (!isAuthURL(xhr.__aetherURL || xhr.responseURL)) return;
        var text = typeof xhr.responseText === "string" ? xhr.responseText : "";
        if (!text) return;
        var res = JSON.parse(text);
        if (res && res.status === 0 && res.data && res.data.token) {
          sendToken(res.data.token);
        }
      } catch (_) {}
    });
    return origSend.apply(this, arguments);
  };

  // Strategy 2: Hook window.fetch
  var origFetch = window.fetch ? window.fetch.bind(window) : null;
  if (origFetch) {
    window.fetch = function() {
      return origFetch.apply(window, arguments).then(function(response) {
        try {
          var resURL = response && response.url ? response.url : "";
          if (isAuthURL(resURL)) {
            response.clone().json().then(function(data) {
              if (data && data.status === 0 && data.data && data.data.token) {
                sendToken(data.data.token);
              }
            }).catch(function() {});
          }
        } catch (_) {}
        return response;
      });
    };
  }

  // Strategy 3: Poll account/info/hg with session cookies (in-memory only)
  if (origFetch) {
    pollTimer = setInterval(function() {
      if (hasSent) {
        clearInterval(pollTimer);
        pollTimer = null;
        return;
      }
      origFetch("https://web-api.hypergryph.com/account/info/hg", {
        method: "GET",
        credentials: "include"
      }).then(function(resp) {
        if (!resp || !resp.ok) return null;
        return resp.json();
      }).then(function(data) {
        if (data && data.code === 0 && data.data && data.data.content) {
          sendToken(data.data.content);
        }
      }).catch(function() {});
    }, 1500);
  }
})();`

// parseHGLoginCallbackToken extracts the token query parameter from the synthetic
// Hypergryph login callback URL without turning literal '+' into spaces.
func parseHGLoginCallbackToken(rawURL string) (string, bool) {
	if !strings.HasPrefix(rawURL, hgLoginCallbackPrefix) {
		return "", false
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", false
	}
	if u.Scheme != "https" || u.Host != "aether.local" || u.Path != "/hg-login-done" {
		return "", false
	}
	safeQuery := strings.ReplaceAll(u.RawQuery, "+", "%2B")
	values, err := url.ParseQuery(safeQuery)
	if err != nil {
		return "", false
	}
	token := strings.TrimSpace(values.Get("token"))
	if token == "" {
		return "", false
	}
	return token, true
}

// NewHypergryphEphemeralLoginFetcher returns an EndfieldLoginTokenFetcher that opens
// a single ephemeral in-memory Hypergryph login window (zero cookies/storage persisted to disk).
func NewHypergryphEphemeralLoginFetcher(getParent func() *mygo.Window) EndfieldLoginTokenFetcher {
	var (
		mu        sync.Mutex
		active    bool
		activeWin *mygo.Window
	)

	releaseSlot := func(target *mygo.Window) {
		mu.Lock()
		if active && (target == nil || activeWin == target) {
			active = false
			activeWin = nil
		}
		mu.Unlock()
	}

	return func(ctx context.Context) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}

		mu.Lock()
		if active {
			existing := activeWin
			mu.Unlock()
			if existing != nil {
				mygo.RunOnMain(func() {
					existing.Restore()
					if !existing.IsVisible() {
						existing.Show()
					}
					existing.Focus()
				})
			}
			return "", errors.New("登录窗口已打开，请在弹出窗口中完成登录")
		}
		active = true
		mu.Unlock()

		type loginResult struct {
			token string
			err   error
		}

		session := mygo.NewEphemeralSession()
		resultCh := make(chan loginResult, 1)

		var (
			resolveOnce sync.Once
			clearOnce   sync.Once
			winMu       sync.Mutex
			loginWin    *mygo.Window
			canceled    bool
		)

		clearSessionAsync := func() {
			clearOnce.Do(func() {
				go func() {
					_ = session.ClearData(mygo.SiteDataAll)
				}()
			})
		}

		resolve := func(token string, err error) {
			resolveOnce.Do(func() {
				resultCh <- loginResult{token: token, err: err}
			})
		}

		var parentWin *mygo.Window
		if getParent != nil {
			parentWin = getParent()
		}

		mygo.RunOnMain(func() {
			winMu.Lock()
			alreadyCanceled := canceled
			winMu.Unlock()
			if alreadyCanceled {
				releaseSlot(nil)
				clearSessionAsync()
				return
			}

			win := mygo.NewWindow(mygo.WindowOptions{
				Title:  hgLoginWindowTitle,
				URL:    hgLoginURL,
				Width:  500,
				Height: 720,
				Parent: parentWin,
				Page: mygo.PageOptions{
					Session:       session,
					Untrusted:     true,
					PreloadScript: hgLoginCaptureScript,
				},
			})

			winMu.Lock()
			loginWin = win
			wasCanceled := canceled
			winMu.Unlock()

			mu.Lock()
			activeWin = win
			mu.Unlock()

			win.Page().OnWillNavigate(func(e *mygo.NavigateEvent) {
				if !strings.HasPrefix(e.URL, hgLoginCallbackPrefix) {
					return
				}
				e.PreventDefault()
				token, ok := parseHGLoginCallbackToken(e.URL)
				if ok {
					resolve(token, nil)
				} else {
					resolve("", errors.New("未从鹰角登录回调中获取到有效凭证，请重试"))
				}
				go func() {
					clearSessionAsync()
					mygo.RunOnMain(func() {
						win.Close()
					})
				}()
			})

			win.OnClosed(func() {
				releaseSlot(win)
				clearSessionAsync()
				resolve("", errors.New("已取消鹰角网页登录同步"))
			})

			if wasCanceled {
				releaseSlot(win)
				clearSessionAsync()
				win.Close()
				return
			}

			win.Show()
			win.Focus()
		})

		select {
		case res := <-resultCh:
			return res.token, res.err
		case <-ctx.Done():
			winMu.Lock()
			canceled = true
			win := loginWin
			winMu.Unlock()

			resolve("", ctx.Err())
			clearSessionAsync()
			if win != nil {
				mygo.RunOnMain(func() {
					win.Close()
				})
			} else {
				releaseSlot(nil)
			}
			return "", ctx.Err()
		}
	}
}
