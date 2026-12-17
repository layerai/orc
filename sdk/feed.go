package sdk

// Feed resolves the sources of the URI schemes it lists in FeedInfo, such as
// layer://trends. orc pins what Resolve returns in orc.lock as the feed's
// snapshot and decides by the feed's on_change policy whether a newer one
// replaces it; the plugin only reports what the source holds now.
type Feed interface {
	Resolve(req FeedRequest) (any, error)
}

// FeedRequest asks for a feed's current snapshot.
type FeedRequest struct {
	// Feed is the feed's name; Source is its source URI.
	Feed   string `json:"feed"`
	Source string `json:"source"`

	// Previous is the hash of the snapshot pinned now, if any.
	Previous string `json:"previous,omitempty"`
}

// A snapshot is any JSON value. Return a list of items as objects with an
// id each, so a reference such as feed.trends#8a1f can select one; the id
// must stay the same while the item does.

//go:wasmexport feed_resolve
func feedResolve() int32 {
	return handle(func(req FeedRequest) (any, error) {
		if registered == nil || registered.Feed == nil {
			return nil, Errorf(CodeNotFound, "the plugin registered no feed")
		}

		return registered.Feed.Resolve(req)
	})
}
