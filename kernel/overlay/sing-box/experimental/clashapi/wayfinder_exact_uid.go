package clashapi

// A pair of distinct, non-root exclude_uid entries is matched individually
// on all auto_redirect output hooks, before DNS and source matching.
func init() {
	registerWayfinderCapability("exact_uid")
}
