package shares

import "sync"

type downloadKind int

const (
	downloadFile downloadKind = iota
	downloadZIP
)

type downloadCounts struct {
	files int
	zips  int
}

type downloadLimiter struct {
	mu        sync.Mutex
	fileLimit int
	zipLimit  int
	clients   map[string]downloadCounts
}

func newDownloadLimiter(fileLimit, zipLimit int) *downloadLimiter {
	return &downloadLimiter{
		fileLimit: fileLimit,
		zipLimit:  zipLimit,
		clients:   make(map[string]downloadCounts),
	}
}

func (limiter *downloadLimiter) acquire(client string, kind downloadKind) (func(), bool) {
	limiter.mu.Lock()
	counts := limiter.clients[client]
	if kind == downloadFile && counts.files >= limiter.fileLimit || kind == downloadZIP && counts.zips >= limiter.zipLimit {
		limiter.mu.Unlock()
		return nil, false
	}
	if kind == downloadFile {
		counts.files++
	} else {
		counts.zips++
	}
	limiter.clients[client] = counts
	limiter.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			limiter.mu.Lock()
			defer limiter.mu.Unlock()
			counts := limiter.clients[client]
			if kind == downloadFile {
				counts.files--
			} else {
				counts.zips--
			}
			if counts.files == 0 && counts.zips == 0 {
				delete(limiter.clients, client)
			} else {
				limiter.clients[client] = counts
			}
		})
	}, true
}
