package config

import (
	"os"
	"testing"
)

func TestMaxConcurrentRecordRequests(t *testing.T) {
	t.Setenv("MB3_MAX_CONCURRENT_RECORD_REQUESTS", "unused")
	if err := os.Unsetenv("MB3_MAX_CONCURRENT_RECORD_REQUESTS"); err != nil {
		t.Fatal(err)
	}
	if got := getMaxConcurrentRecordRequests(); got != 1 {
		t.Fatalf("default=%d; want 1", got)
	}
	t.Setenv("MB3_MAX_CONCURRENT_RECORD_REQUESTS", "2")
	if got := getMaxConcurrentRecordRequests(); got != 2 {
		t.Fatalf("configured=%d; want 2", got)
	}
}

func TestMaxConcurrentRecordRequestsRejectsInvalidValues(t *testing.T) {
	for _, value := range []string{"", "0", "-1", "1.5", "many", "999999999999999999999"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("MB3_MAX_CONCURRENT_RECORD_REQUESTS", value)
			defer func() {
				if recover() == nil {
					t.Error("invalid capacity should fail startup")
				}
			}()
			getMaxConcurrentRecordRequests()
		})
	}
}
