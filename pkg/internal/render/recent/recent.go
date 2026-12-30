// Package recent keeps the values used last, within a number of bytes: what a
// render worked out and may need again, a shading, an image or a colour space.
package recent

import "container/list"

// Cache keeps the values used last, each counted in the bytes it holds. The zero
// value is empty and ready to use. It is not safe for concurrent use.
type Cache[K comparable, V any] struct {
	entries map[K]*list.Element
	// order holds an entry for each value, the last used first.
	order list.List
	// held is what the entries count together.
	held int64
}

// entry is one value of a [Cache] and what it counts.
type entry[K comparable, V any] struct {
	key   K
	value V
	bytes int64
}

// Get returns what is kept for key.
func (c *Cache[K, V]) Get(key K) (V, bool) {
	return c.use(c.entries[key])
}

// GetWritten is [Cache.Get] for a key held as bytes, which it does not copy.
func GetWritten[V any](c *Cache[string, V], key []byte) (V, bool) {
	return c.use(c.entries[string(key)])
}

// use returns the value of e, nil for none, as the last used.
func (c *Cache[K, V]) use(e *list.Element) (V, bool) {
	if e == nil {
		var none V
		return none, false
	}
	c.order.MoveToFront(e)
	return e.Value.(entry[K, V]).value, true //nolint:errcheck,forcetypeassert // order holds nothing else
}

// Put keeps value, of the bytes given, for key, which c does not hold. The
// values used longest ago give way until those left count limit bytes at most;
// value itself stays, whatever it counts.
func (c *Cache[K, V]) Put(key K, value V, bytes, limit int64) {
	if c.entries == nil {
		c.entries = make(map[K]*list.Element)
	}
	c.entries[key] = c.order.PushFront(entry[K, V]{key: key, value: value, bytes: bytes})
	c.held += bytes
	c.shrink(limit, 1)
}

// Held returns what the values kept count together.
func (c *Cache[K, V]) Held() int64 { return c.held }

// Shrink drops the values used longest ago until those left count limit bytes at
// most.
func (c *Cache[K, V]) Shrink(limit int64) { c.shrink(limit, 0) }

func (c *Cache[K, V]) shrink(limit int64, keep int) {
	for c.held > limit && c.order.Len() > keep {
		old := c.order.Remove(c.order.Back()).(entry[K, V]) //nolint:errcheck,forcetypeassert // as in Get
		delete(c.entries, old.key)
		c.held -= old.bytes
	}
}
