package page

import "container/list"

// recent keeps the values one render used last, each counted in the bytes it
// holds. The zero value is empty and ready to use.
type recent[K comparable, V any] struct {
	entries map[K]*list.Element
	// order holds a recentEntry for each entry, the last used first.
	order list.List
	// held is what the entries count together.
	held int64
}

// recentEntry is one value of a [recent] and what it counts.
type recentEntry[K comparable, V any] struct {
	key   K
	value V
	bytes int64
}

// get returns what is kept for key.
func (c *recent[K, V]) get(key K) (V, bool) {
	e, ok := c.entries[key]
	if !ok {
		var none V
		return none, false
	}
	c.order.MoveToFront(e)
	return e.Value.(recentEntry[K, V]).value, true //nolint:errcheck,forcetypeassert // order holds nothing else
}

// put keeps value, of the bytes given, for key, which c does not hold.
func (c *recent[K, V]) put(key K, value V, bytes int64) {
	if c.entries == nil {
		c.entries = make(map[K]*list.Element)
	}
	c.entries[key] = c.order.PushFront(recentEntry[K, V]{key: key, value: value, bytes: bytes})
	c.held += bytes
}

// shrink drops the values used longest ago until those left count limit bytes at
// most, or are keep alone.
func (c *recent[K, V]) shrink(limit int64, keep int) {
	for c.held > limit && c.order.Len() > keep {
		old := c.order.Remove(c.order.Back()).(recentEntry[K, V]) //nolint:errcheck,forcetypeassert // as in get
		delete(c.entries, old.key)
		c.held -= old.bytes
	}
}
