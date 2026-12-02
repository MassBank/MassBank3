package mb3server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
)

type blockingRecordsService struct {
	*searchServiceStub
	entered    chan struct{}
	release    chan struct{}
	blockFirst int32
	started    atomic.Int32
	firstError bool
	firstPanic bool
}

func (s *blockingRecordsService) GetRecords(_ context.Context, _, _, _ []string, _, _, _, _, _ string, _ float64, _ string, _ []string, _ int32, _, _ []string, _ float64, _, _, _ string) (ImplResponse, error) {
	call := s.started.Add(1)
	if call <= s.blockFirst {
		s.entered <- struct{}{}
		// Model work which ignores cancellation, as the current DB calls do.
		<-s.release
	}
	if call == 1 && s.firstPanic {
		panic("test panic")
	}
	if call == 1 && s.firstError {
		return Response(http.StatusInternalServerError, nil), errors.New("test error")
	}
	return Response(http.StatusOK, []MbRecord{}), nil
}

func (s *blockingRecordsService) GetRecord(_ context.Context, accession string) (ImplResponse, error) {
	return Response(http.StatusOK, MbRecord{Accession: accession}), nil
}

func (s *blockingRecordsService) GetVersion(context.Context) (ImplResponse, error) {
	return Response(http.StatusOK, "test"), nil
}

func newBlockingRecordsService(limit int) *blockingRecordsService {
	return &blockingRecordsService{
		searchServiceStub: &searchServiceStub{},
		entered:           make(chan struct{}, limit), release: make(chan struct{}), blockFirst: int32(limit),
	}
}

func limitedRecordsRouter(service *blockingRecordsService, limit int) http.Handler {
	return NewRouter(WithSearchQueryValidation(WithRecordRequestLimit(NewDefaultAPIController(service), limit)))
}

func TestRecordRequestLimitBoundsWork(t *testing.T) {
	for _, limit := range []int{1, 2} {
		t.Run(strconv.Itoa(limit), func(t *testing.T) {
			service := newBlockingRecordsService(limit)
			router := limitedRecordsRouter(service, limit)
			finished := make(chan int, limit)
			for i := 0; i < limit; i++ {
				go func() {
					response := httptest.NewRecorder()
					router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/records?inchi_key=EXAMPLE", nil))
					finished <- response.Code
				}()
				<-service.entered
			}
			t.Cleanup(func() {
				close(service.release)
				for i := 0; i < limit; i++ {
					if status := <-finished; status != http.StatusOK {
						t.Errorf("admitted request status=%d; want 200", status)
					}
				}
			})
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/records", nil))
			if response.Code != http.StatusServiceUnavailable || service.started.Load() != int32(limit) {
				t.Errorf("overflow status=%d retrieval calls=%d; want 503 and %d", response.Code, service.started.Load(), limit)
			}
			if response.Header().Get("Content-Type") != "application/json; charset=UTF-8" {
				t.Errorf("overflow response is not JSON: %s", response.Body.String())
			}
			for _, path := range []string{"/records/search", "/records/count", "/records/MSBNK-test-TST00001", "/version"} {
				response := httptest.NewRecorder()
				router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
				if response.Code != http.StatusOK {
					t.Errorf("lightweight route %s blocked: %d", path, response.Code)
				}
			}
			response = httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/records?inchikey=EXAMPLE", nil))
			if response.Code != http.StatusBadRequest {
				t.Errorf("unsupported query should remain 400 during saturation; got %d", response.Code)
			}
		})
	}
}

func TestRecordRequestLimitReleasesAfterCompletion(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(strconv.FormatBool(fail), func(t *testing.T) {
			service := newBlockingRecordsService(1)
			service.firstError = fail
			router := limitedRecordsRouter(service, 1)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			finished := make(chan int, 1)
			go func() {
				response := httptest.NewRecorder()
				router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/records", nil).WithContext(ctx))
				finished <- response.Code
			}()
			<-service.entered
			cancel()
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/records", nil))
			if response.Code != http.StatusServiceUnavailable {
				t.Errorf("canceled request released a slot while its DB work is still running: %d", response.Code)
			}
			close(service.release)
			want := http.StatusOK
			if fail {
				want = http.StatusInternalServerError
			}
			if status := <-finished; status != want {
				t.Errorf("first status=%d; want %d", status, want)
			}
			response = httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/records", nil))
			if response.Code != http.StatusOK {
				t.Errorf("slot not released after completion: %d", response.Code)
			}
		})
	}
}

func TestRecordRequestLimitDoesNotStartCanceledWork(t *testing.T) {
	service := newBlockingRecordsService(0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	response := httptest.NewRecorder()
	router := limitedRecordsRouter(service, 1)
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/records", nil).WithContext(ctx))
	if response.Code != http.StatusRequestTimeout || service.started.Load() != 0 {
		t.Fatalf("status=%d calls=%d; want 408 and no retrieval", response.Code, service.started.Load())
	}
	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/records", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("canceled request leaked a slot: %d", response.Code)
	}
}

func TestRecordRequestLimitReleasesAfterPanic(t *testing.T) {
	service := newBlockingRecordsService(0)
	service.firstPanic = true
	router := limitedRecordsRouter(service, 1)
	func() {
		defer func() {
			if recover() == nil {
				t.Error("expected test panic")
			}
		}()
		router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/records", nil))
	}()
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/records", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("slot leaked after panic: %d", response.Code)
	}
}

func TestRecordRequestLimitRequiresPositiveCapacity(t *testing.T) {
	for _, limit := range []int{-1, 0} {
		t.Run(strconv.Itoa(limit), func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("expected invalid capacity to panic")
				}
			}()
			WithRecordRequestLimit(NewDefaultAPIController(&searchServiceStub{}), limit)
		})
	}
}

type blockingResponseWriter struct {
	header  http.Header
	entered chan struct{}
	release chan struct{}
}

func (w *blockingResponseWriter) Header() http.Header { return w.header }
func (w *blockingResponseWriter) WriteHeader(int)     {}
func (w *blockingResponseWriter) Write(data []byte) (int, error) {
	close(w.entered)
	<-w.release
	return len(data), nil
}

func TestRecordRequestLimitHoldsThroughEncoding(t *testing.T) {
	service := newBlockingRecordsService(0)
	router := limitedRecordsRouter(service, 1)
	writer := &blockingResponseWriter{header: make(http.Header), entered: make(chan struct{}), release: make(chan struct{})}
	finished := make(chan struct{})
	go func() {
		router.ServeHTTP(writer, httptest.NewRequest(http.MethodGet, "/records", nil))
		close(finished)
	}()
	<-writer.entered
	t.Cleanup(func() { close(writer.release); <-finished })
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/records", nil))
	if response.Code != http.StatusServiceUnavailable || service.started.Load() != 1 {
		t.Fatalf("slot released during response encoding: status=%d calls=%d", response.Code, service.started.Load())
	}
}

func TestRecordRequestLimitSharesCapacityBetweenRouteAccessors(t *testing.T) {
	service := newBlockingRecordsService(1)
	limited := WithRecordRequestLimit(NewDefaultAPIController(service), 1)
	router := NewRouter(limited)
	finished := make(chan struct{})
	go func() {
		limited.Routes()["GetRecords"].HandlerFunc(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/records", nil))
		close(finished)
	}()
	<-service.entered
	t.Cleanup(func() { close(service.release); <-finished })
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/records", nil))
	if response.Code != http.StatusServiceUnavailable || service.started.Load() != 1 {
		t.Fatalf("route accessors have separate capacity: status=%d calls=%d", response.Code, service.started.Load())
	}
}
