package data

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPageCacheSharesOneFetchBetweenTabs(t *testing.T) {
	now := time.Now()
	c := &pageCache{ttl: 10 * time.Second, now: func() time.Time { return now }}
	var calls atomic.Int32
	fetch := func(_ string, response any) error {
		calls.Add(1)
		time.Sleep(10 * time.Millisecond)
		*response.(*[]NotificationData) = []NotificationData{{Id: "1"}}
		return nil
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			got, err := c.get("notifications?page=1", fetch)
			if err != nil || len(got) != 1 {
				t.Errorf("got %v, %v", got, err)
			}
		})
	}
	wg.Wait()
	require.EqualValues(t, 1, calls.Load())

	now = now.Add(11 * time.Second)
	_, err := c.get("notifications?page=1", fetch)
	require.NoError(t, err)
	require.EqualValues(t, 2, calls.Load(), "an old page is fetched again")
}

func TestPageCacheDoesNotKeepFailures(t *testing.T) {
	c := &pageCache{ttl: time.Minute, now: time.Now}
	_, err := c.get("p", func(string, any) error { return errors.New("rate limited") })
	require.Error(t, err)
	_, err = c.get("p", func(string, any) error { return nil })
	require.NoError(t, err)
}
