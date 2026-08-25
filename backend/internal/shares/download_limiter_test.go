package shares

import "testing"

func TestDownloadLimiterKeepsFileAndZIPCapacityIndependent(t *testing.T) {
	limiter := newDownloadLimiter(2, 1)
	releaseFile1, ok := limiter.acquire("192.0.2.1", downloadFile)
	if !ok {
		t.Fatal("expected first file permit")
	}
	releaseFile2, ok := limiter.acquire("192.0.2.1", downloadFile)
	if !ok {
		t.Fatal("expected second file permit")
	}
	if _, ok := limiter.acquire("192.0.2.1", downloadFile); ok {
		t.Fatal("expected file capacity rejection")
	}
	releaseZIP, ok := limiter.acquire("192.0.2.1", downloadZIP)
	if !ok {
		t.Fatal("expected independent ZIP permit")
	}
	if _, ok := limiter.acquire("192.0.2.1", downloadZIP); ok {
		t.Fatal("expected ZIP capacity rejection")
	}
	if _, ok := limiter.acquire("192.0.2.2", downloadFile); !ok {
		t.Fatal("expected independent client capacity")
	}

	releaseFile1()
	releaseFile1()
	if _, ok := limiter.acquire("192.0.2.1", downloadFile); !ok {
		t.Fatal("expected released file capacity")
	}
	releaseFile2()
	releaseZIP()
}

func TestDownloadLimiterRemovesIdleClients(t *testing.T) {
	limiter := newDownloadLimiter(1, 1)
	release, ok := limiter.acquire("192.0.2.1", downloadFile)
	if !ok {
		t.Fatal("expected file permit")
	}
	release()
	if len(limiter.clients) != 0 {
		t.Fatalf("idle limiter entries retained: %#v", limiter.clients)
	}
	if _, ok := limiter.acquire("192.0.2.1", downloadFile); !ok {
		t.Fatal("failed acquisition consumed capacity")
	}
}
