package mb3server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

type searchFilters struct {
	contributor, instrumentType, msType                     []string
	ionMode, splash, compoundName, compoundClass, exactMass string
	massTolerance                                           float64
	formula                                                 string
	peaks                                                   []string
	intensity                                               int32
	neutralLoss, peakList                                   []string
	peakListThreshold                                       float64
	inchi, inchiKey, substructure                           string
}

type searchServiceStub struct {
	DefaultAPIServicer
	calls   int
	filters searchFilters
}

func (s *searchServiceStub) GetRecords(_ context.Context, contributor, instrumentType, msType []string, ionMode, splash, compoundName, compoundClass, exactMass string, massTolerance float64, formula string, peaks []string, intensity int32, neutralLoss, peakList []string, peakListThreshold float64, inchi, inchiKey, substructure string) (ImplResponse, error) {
	s.calls++
	s.filters = searchFilters{contributor, instrumentType, msType, ionMode, splash, compoundName, compoundClass, exactMass, massTolerance, formula, peaks, intensity, neutralLoss, peakList, peakListThreshold, inchi, inchiKey, substructure}
	return Response(http.StatusOK, []MbRecord{{Accession: "MSBNK-test-TST00001"}}), nil
}

func (s *searchServiceStub) GetSearchResults(ctx context.Context, contributor, instrumentType, msType []string, ionMode, splash, compoundName, compoundClass, exactMass string, massTolerance float64, formula string, peaks []string, intensity int32, neutralLoss, peakList []string, peakListThreshold float64, inchi, inchiKey, substructure string) (ImplResponse, error) {
	_, _ = s.GetRecords(ctx, contributor, instrumentType, msType, ionMode, splash, compoundName, compoundClass, exactMass, massTolerance, formula, peaks, intensity, neutralLoss, peakList, peakListThreshold, inchi, inchiKey, substructure)
	return Response(http.StatusOK, SearchResult{Data: []SearchResultDataInner{{Accession: "MSBNK-test-TST00001"}}}), nil
}

func (s *searchServiceStub) GetCount(context.Context) (ImplResponse, error) {
	s.calls++
	return Response(http.StatusOK, 1), nil
}

func searchTestRouter(service *searchServiceStub) http.Handler {
	return NewRouter(WithSearchQueryValidation(NewDefaultAPIController(service)))
}

func TestSearchRejectsUnsupportedParameters(t *testing.T) {
	for _, path := range []string{"/records", "/records/search"} {
		for _, query := range []string{
			"inchikey=EXAMPLE", "search=EXAMPLE", "query=EXAMPLE", "limit=10",
			"inchi_key=EXAMPLE&limit=10", "compound_name=mellein&inchikey=EXAMPLE",
			"unknown=", "unknown", "=EXAMPLE", "in%63hikey=EXAMPLE",
		} {
			t.Run(path+"?"+query, func(t *testing.T) {
				service := &searchServiceStub{}
				response := httptest.NewRecorder()
				searchTestRouter(service).ServeHTTP(response, httptest.NewRequest(http.MethodGet, path+"?"+query, nil))
				if response.Code != http.StatusBadRequest || service.calls != 0 {
					t.Fatalf("status=%d, service calls=%d; want 400 and no retrieval", response.Code, service.calls)
				}
				var message string
				if err := json.Unmarshal(response.Body.Bytes(), &message); err != nil || !strings.Contains(message, "unsupported query parameter") {
					t.Fatalf("expected a JSON error explaining unsupported parameters; got %q", response.Body.String())
				}
			})
		}
	}
}

func TestSearchForwardsDocumentedFilters(t *testing.T) {
	// All documented filters, including the frontend's comma-separated browse
	// selections and encoded peak-list tuples, must reach the service unchanged.
	query := "contributor=AAFC,UFZ&instrument_type=ESI-TOF,LC-ESI-QTOF&ms_type=MS2,MS3&ion_mode=NEGATIVE&splash=splash10-example&compound_name=natural+product&compound_class=Flavonoids&exact_mass=122.02&mass_tolerance=0.1&formula=C6H7N5&peaks=147.063,148.0&intensity=100&neutral_loss=18.0,44.0&peak_list=133.0648%3B225%2C151.0754%3B94&peak_list_threshold=0.9&inchi=InChI%3D1S%2Fexample&inchi_key=KWILGNNWGSNMPA-UHFFFAOYSA-N&substructure=CC%28O%29"
	want := searchFilters{
		contributor: []string{"AAFC", "UFZ"}, instrumentType: []string{"ESI-TOF", "LC-ESI-QTOF"}, msType: []string{"MS2", "MS3"},
		ionMode: "NEGATIVE", splash: "splash10-example", compoundName: "natural product", compoundClass: "Flavonoids", exactMass: "122.02",
		massTolerance: 0.1, formula: "C6H7N5", peaks: []string{"147.063", "148.0"}, intensity: 100,
		neutralLoss: []string{"18.0", "44.0"}, peakList: []string{"133.0648;225", "151.0754;94"}, peakListThreshold: 0.9,
		inchi: "InChI=1S/example", inchiKey: "KWILGNNWGSNMPA-UHFFFAOYSA-N", substructure: "CC(O)",
	}
	for _, path := range []string{"/records", "/records/search"} {
		t.Run(path, func(t *testing.T) {
			service := &searchServiceStub{}
			response := httptest.NewRecorder()
			searchTestRouter(service).ServeHTTP(response, httptest.NewRequest(http.MethodGet, path+"?"+query, nil))
			if response.Code != http.StatusOK || service.calls != 1 || !reflect.DeepEqual(service.filters, want) {
				t.Fatalf("status=%d calls=%d filters=%+v; want 200, one call and %+v", response.Code, service.calls, service.filters, want)
			}
			if !strings.Contains(response.Body.String(), `"accession":"MSBNK-test-TST00001"`) {
				t.Fatalf("service result lost: %s", response.Body.String())
			}
		})
	}
}

func TestSearchPreservesEmptyAndFrontendQueries(t *testing.T) {
	for _, path := range []string{"/records", "/records/search"} {
		for _, query := range []string{"", "?", "?compound_name=", "?inchi_key=", "?mass_tolerance=", "?contributor=AAFC,UFZ&ms_type=MS2&ion_mode=NEGATIVE", "?inchi_key=KWILGNNWGSNMPA-UHFFFAOYSA-N", "?peak_list=133.0648%3B225%2C151.0754%3B94&peak_list_threshold=0.8"} {
			t.Run(path+query, func(t *testing.T) {
				service := &searchServiceStub{}
				response := httptest.NewRecorder()
				searchTestRouter(service).ServeHTTP(response, httptest.NewRequest(http.MethodGet, path+query, nil))
				if response.Code != http.StatusOK || service.calls != 1 {
					t.Fatalf("status=%d calls=%d; want 200 and one call", response.Code, service.calls)
				}
				// The generated parser treats an explicit empty tolerance as
				// zero. Parameter-name validation preserves that value behavior.
				if query == "?mass_tolerance=" && service.filters.massTolerance != 0 {
					t.Fatalf("empty tolerance changed: %v", service.filters.massTolerance)
				}
			})
		}
	}
}

func TestSearchRejectsMalformedQueries(t *testing.T) {
	for _, path := range []string{"/records", "/records/search"} {
		for _, query := range []string{"inchi_key=%zz", "inchi_key=EXAMPLE;limit=10", "mass_tolerance=bad", "intensity=0", "intensity=1001", "peak_list_threshold=1.1"} {
			t.Run(path+"?"+query, func(t *testing.T) {
				service := &searchServiceStub{}
				response := httptest.NewRecorder()
				searchTestRouter(service).ServeHTTP(response, httptest.NewRequest(http.MethodGet, path+"?"+query, nil))
				if response.Code != http.StatusBadRequest || service.calls != 0 {
					t.Fatalf("status=%d calls=%d; want 400 and no retrieval", response.Code, service.calls)
				}
			})
		}
	}
}

func TestSearchValidationWithMountedBasePath(t *testing.T) {
	for _, base := range []string{"/", "/MassBank-api"} {
		t.Run(base, func(t *testing.T) {
			service := &searchServiceStub{}
			router := chi.NewRouter()
			router.Mount(base, searchTestRouter(service))
			for _, path := range []string{"/records", "/records/search"} {
				response := httptest.NewRecorder()
				router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, strings.TrimSuffix(base, "/")+path+"?inchikey=EXAMPLE", nil))
				if response.Code != http.StatusBadRequest || service.calls != 0 {
					t.Fatalf("status=%d calls=%d; want 400 and no retrieval", response.Code, service.calls)
				}
			}
		})
	}
}

func TestSearchValidationLeavesOtherRoutesAlone(t *testing.T) {
	service := &searchServiceStub{}
	response := httptest.NewRecorder()
	searchTestRouter(service).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/records/count?query=ignored", nil))
	if response.Code != http.StatusOK || service.calls != 1 || response.Body.String() != "1\n" {
		t.Fatalf("unrelated route changed: status=%d calls=%d body=%q", response.Code, service.calls, response.Body.String())
	}
}

func TestSearchValidationReportsAllUnsupportedNames(t *testing.T) {
	service := &searchServiceStub{}
	response := httptest.NewRecorder()
	searchTestRouter(service).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/records?search=value&inchi_key=EXAMPLE&limit=10", nil))
	var message string
	if err := json.Unmarshal(response.Body.Bytes(), &message); err != nil {
		t.Fatal(err)
	}
	want := `unsupported query parameters: "limit", "search"; use the documented filter names (e.g. inchi_key)`
	if response.Code != http.StatusBadRequest || service.calls != 0 || message != want {
		t.Fatalf("status=%d calls=%d message=%q; want 400, no calls and %q", response.Code, service.calls, message, want)
	}
}

func TestSearchValidationPreservesRepeatedFilterBehavior(t *testing.T) {
	service := &searchServiceStub{}
	response := httptest.NewRecorder()
	searchTestRouter(service).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/records?inchi_key=FIRST&inchi_key=SECOND", nil))
	if response.Code != http.StatusOK || service.calls != 1 || service.filters.inchiKey != "FIRST" {
		t.Fatalf("repeated filter changed: status=%d calls=%d inchi_key=%q", response.Code, service.calls, service.filters.inchiKey)
	}
}

func TestSearchValidationViaRoutesMap(t *testing.T) {
	service := &searchServiceStub{}
	routes := WithSearchQueryValidation(NewDefaultAPIController(service)).Routes()
	for _, name := range []string{"GetRecords", "GetSearchResults"} {
		response := httptest.NewRecorder()
		routes[name].HandlerFunc(response, httptest.NewRequest(http.MethodGet, routes[name].Pattern+"?inchikey=EXAMPLE", nil))
		if response.Code != http.StatusBadRequest || service.calls != 0 {
			t.Fatalf("%s: status=%d calls=%d; want 400 and no retrieval", name, response.Code, service.calls)
		}
	}
}

type benchmarkBulkService struct {
	DefaultAPIServicer
	record string
	calls  int
}

func (s *benchmarkBulkService) GetRecords(_ context.Context, _, _, _ []string, _, _, _, _, _ string, _ float64, _ string, _ []string, _ int32, _, _ []string, _ float64, _, _, _ string) (ImplResponse, error) {
	s.calls++
	// Model the full-record conversion and response encoding with a bounded
	// synthetic dataset. This is not a measurement of production heap peaks.
	records := make([]MbRecord, 0, 1000)
	for i := 0; i < cap(records); i++ {
		record, err := ConvertJsonStringToMb3Record(s.record)
		if err != nil {
			return Response(http.StatusInternalServerError, nil), err
		}
		records = append(records, *record)
	}
	return Response(http.StatusOK, records), nil
}

func BenchmarkUnsupportedRecordsQuery(b *testing.B) {
	for _, validated := range []bool{false, true} {
		name, status := "unvalidated", http.StatusOK
		if validated {
			name, status = "validated", http.StatusBadRequest
		}
		b.Run(name, func(b *testing.B) {
			service := &benchmarkBulkService{record: `{"accession":"MSBNK-test-TST00001","title":"` + strings.Repeat("x", 1024) + `"}`}
			controller := NewDefaultAPIController(service)
			handler := controller.GetRecords
			if validated {
				handler = WithSearchQueryValidation(controller).Routes()["GetRecords"].HandlerFunc
			}
			request := httptest.NewRequest(http.MethodGet, "/records?inchikey=EXAMPLE", nil)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				response := httptest.NewRecorder()
				handler(response, request)
				if response.Code != status {
					b.Fatalf("status=%d; want %d", response.Code, status)
				}
			}
			b.StopTimer()
			if (validated && service.calls != 0) || (!validated && service.calls != b.N) {
				b.Fatalf("unexpected service calls: %d", service.calls)
			}
		})
	}
}
