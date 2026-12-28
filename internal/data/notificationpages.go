package data

import (
	"slices"
	"sync"
	"time"
)

// notificationPageTTL is long enough for every tab of one refresh to read the
// same page, and short enough that a manual refresh is not served old data.
const notificationPageTTL = 10 * time.Second

// Every notifications tab pages through the same inbox and filters it locally,
// so without sharing, eight tabs cost eight times the REST requests.
var notificationPages = &pageCache{ttl: notificationPageTTL, now: time.Now}

// commentAuthors maps a comment's API URL to its author's login, which never
// changes, so each comment is looked up once.
var commentAuthors sync.Map

type pageCache struct {
	ttl   time.Duration
	now   func() time.Time
	mu    sync.Mutex
	pages map[string]*cachedPage
}

type cachedPage struct {
	done          chan struct{}
	fetched       time.Time
	notifications []NotificationData
	err           error
}

// get returns the page at path, fetching it at most once per TTL. Callers that
// arrive during a fetch wait for it; a failed fetch is not kept.
func (c *pageCache) get(
	path string,
	fetch func(path string, response any) error,
) ([]NotificationData, error) {
	c.mu.Lock()
	for p, page := range c.pages {
		if !page.fetched.IsZero() && c.now().Sub(page.fetched) >= c.ttl {
			delete(c.pages, p)
		}
	}
	page, ok := c.pages[path]
	if !ok {
		page = &cachedPage{done: make(chan struct{})}
		if c.pages == nil {
			c.pages = make(map[string]*cachedPage)
		}
		c.pages[path] = page
	}
	c.mu.Unlock()

	if ok {
		<-page.done
		return slices.Clone(page.notifications), page.err
	}

	page.err = fetch(path, &page.notifications)
	c.mu.Lock()
	page.fetched = c.now()
	if page.err != nil {
		delete(c.pages, path)
	}
	c.mu.Unlock()
	close(page.done)
	return slices.Clone(page.notifications), page.err
}
