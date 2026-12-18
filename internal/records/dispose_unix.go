//go:build !windows

package records

import "errors"

const nativeDisposal = false

type pinnedNode struct{ spec nativeNode }

func pinNode(n nativeNode) (*pinnedNode, error) {
	return nil, errors.New("native handle-based session removal is unavailable on this platform")
}
func (p *pinnedNode) close() error { return nil }
func (p *pinnedNode) remove() error {
	return errors.New("native handle-based session removal is unavailable on this platform")
}
