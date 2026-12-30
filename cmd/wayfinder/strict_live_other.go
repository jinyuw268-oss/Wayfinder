//go:build !linux

package main

func configureStrictLiveSources(*strictLocalSources, string, string, string, bool, bool) (func(), error) {
	return nil, errStrictFieldAuthorities
}
