package mb3server

import (
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// WithSearchQueryValidation rejects unsupported parameters before the generated
// search handlers can turn a misspelled filter into an unfiltered retrieval.
// Keep this wrapper outside generated files so API regeneration preserves it.
func WithSearchQueryValidation(api Router) Router {
	return searchQueryRouter{api}
}

type searchQueryRouter struct {
	Router
}

func (api searchQueryRouter) Routes() Routes {
	routes := api.Router.Routes()
	for name, route := range routes {
		routes[name] = validateSearchQueryRoute(route)
	}
	return routes
}

func (api searchQueryRouter) OrderedRoutes() []Route {
	routes := api.Router.OrderedRoutes()
	for i, route := range routes {
		routes[i] = validateSearchQueryRoute(route)
	}
	return routes
}

func validateSearchQueryRoute(route Route) Route {
	if route.Method != http.MethodGet || (route.Pattern != "/records" && route.Pattern != "/records/search") {
		return route
	}
	next := route.HandlerFunc
	route.HandlerFunc = func(w http.ResponseWriter, r *http.Request) {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			DefaultErrorHandler(w, r, &ParsingError{Err: err}, nil)
			return
		}
		var unsupported []string
		for name := range query {
			// The filter names shared by /records and /records/search in
			// api/openapi.yaml. Value parsing stays in the generated handlers.
			switch name {
			case "contributor", "instrument_type", "ms_type", "ion_mode",
				"splash", "compound_name", "compound_class", "exact_mass",
				"mass_tolerance", "formula", "peaks", "intensity", "neutral_loss",
				"peak_list", "peak_list_threshold", "inchi", "inchi_key", "substructure":
			default:
				unsupported = append(unsupported, fmt.Sprintf("%q", name))
			}
		}
		if len(unsupported) > 0 {
			sort.Strings(unsupported)
			err := fmt.Errorf("unsupported query parameters: %s; use the documented filter names (e.g. inchi_key)", strings.Join(unsupported, ", "))
			DefaultErrorHandler(w, r, &ParsingError{Err: err}, nil)
			return
		}
		next(w, r)
	}
	return route
}
