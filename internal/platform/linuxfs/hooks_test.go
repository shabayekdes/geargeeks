//go:build linux && amd64

package linuxfs

type hookOps struct {
	base       kernelOps
	openat2Fn  func(dirfd int, path string, how openHow) (int, error)
	statxFn    func(dirfd int, path string, flags int, mask uint32) (statxRecord, error)
	getdentsFn func(fd int, buf []byte) (int, error)
	closeFn    func(fd int) error
}

func (h *hookOps) baseOps() kernelOps {
	if h.base != nil {
		return h.base
	}
	return rawOps{}
}

func (h *hookOps) openat2(dirfd int, path string, how openHow) (int, error) {
	if h.openat2Fn != nil {
		return h.openat2Fn(dirfd, path, how)
	}
	return h.baseOps().openat2(dirfd, path, how)
}

func (h *hookOps) statx(dirfd int, path string, flags int, mask uint32) (statxRecord, error) {
	if h.statxFn != nil {
		return h.statxFn(dirfd, path, flags, mask)
	}
	return h.baseOps().statx(dirfd, path, flags, mask)
}

func (h *hookOps) getdents(fd int, buf []byte) (int, error) {
	if h.getdentsFn != nil {
		return h.getdentsFn(fd, buf)
	}
	return h.baseOps().getdents(fd, buf)
}

func (h *hookOps) close(fd int) error {
	if h.closeFn != nil {
		return h.closeFn(fd)
	}
	return h.baseOps().close(fd)
}
