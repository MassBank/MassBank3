package mb3server

import "net/http"

// WithRecordRequestLimit bounds simultaneous full-record requests per process.
// All GET /records queries share the limit, including filtered requests: a valid
// filter can still match a large result. Other endpoints do not consume slots.
// maxConcurrent must be positive. Requests exceeding it receive 503, without
// queuing or starting retrieval.
func WithRecordRequestLimit(api Router, maxConcurrent int) Router {
	if maxConcurrent < 1 {
		panic("maxConcurrent must be positive")
	}
	return recordRequestRouter{Router: api, slots: make(chan struct{}, maxConcurrent)}
}

type recordRequestRouter struct {
	Router
	slots chan struct{}
}

func (api recordRequestRouter) Routes() Routes {
	routes := api.Router.Routes()
	for name, route := range routes {
		routes[name] = api.limitRoute(route)
	}
	return routes
}

func (api recordRequestRouter) OrderedRoutes() []Route {
	routes := api.Router.OrderedRoutes()
	for i, route := range routes {
		routes[i] = api.limitRoute(route)
	}
	return routes
}

func (api recordRequestRouter) limitRoute(route Route) Route {
	if route.Method != http.MethodGet || route.Pattern != "/records" {
		return route
	}
	next := route.HandlerFunc
	route.HandlerFunc = func(w http.ResponseWriter, r *http.Request) {
		if r.Context().Err() != nil {
			status := http.StatusRequestTimeout
			_ = EncodeJSONResponse("request canceled before record retrieval", &status, w)
			return
		}
		select {
		case api.slots <- struct{}{}:
			// Hold the slot through response encoding. Cancellation alone
			// must not release it while uncancelable database work still runs.
			defer func() { <-api.slots }()
			next(w, r)
		default:
			status := http.StatusServiceUnavailable
			_ = EncodeJSONResponse("full-record request capacity reached; retry later with backoff", &status, w)
		}
	}
	return route
}
