package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	"github.com/conductorone/baton-greenhouse/pkg/models"
	v2 "github.com/conductorone/baton-sdk/pb/c1/connector/v2"
	"github.com/conductorone/baton-sdk/pkg/uhttp"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// getFunc sends an authenticated GET and decodes the response into target.
type getFunc func(ctx context.Context, u *url.URL, target any, rl *v2.RateLimitDescription) (*http.Response, error)

// send builds and sends a request with the given auth options. Greenhouse's error
// body is decoded by uhttp and included in the returned error.
func send(
	ctx context.Context,
	hc *uhttp.BaseHttpClient,
	method string,
	u *url.URL,
	auth []uhttp.RequestOption,
	body any,
	target any,
	rl *v2.RateLimitDescription,
) (*http.Response, error) {
	opts := append([]uhttp.RequestOption{uhttp.WithAcceptJSONHeader()}, auth...)
	if body != nil {
		opts = append(opts, uhttp.WithJSONBody(body))
	}

	req, err := hc.NewRequest(ctx, method, u, opts...)
	if err != nil {
		return nil, fmt.Errorf("failed to build request: %w", err)
	}

	doOpts := []uhttp.DoOption{uhttp.WithErrorResponse(&models.APIError{})}
	// Some endpoints answer with no body (204) or a body callers don't read; decoding
	// those into a nil target would turn a successful call into an error.
	if target != nil {
		doOpts = append(doOpts, uhttp.WithJSONResponse(target))
	}
	if rl != nil {
		doOpts = append(doOpts, uhttp.WithRatelimitData(rl))
	}

	res, err := hc.Do(req, doOpts...)
	if err != nil {
		return res, fmt.Errorf("request failed: %w", err)
	}
	return res, nil
}

// endpointURL joins an endpoint path onto the base URL and adds the query params.
func endpointURL(baseURL, endpoint string, params map[string]interface{}) (*url.URL, error) {
	joined, err := url.JoinPath(baseURL, endpoint)
	if err != nil {
		return nil, fmt.Errorf("cannot build URL for %s: %w", endpoint, err)
	}
	u, err := url.Parse(joined)
	if err != nil {
		return nil, fmt.Errorf("cannot parse URL: %w", err)
	}
	if len(params) > 0 {
		u.RawQuery = queryValues(params).Encode()
	}
	return u, nil
}

// firstPageURL builds the URL of the first page of a list endpoint.
func firstPageURL(baseURL, endpoint string, params map[string]interface{}) (string, error) {
	u, err := endpointURL(baseURL, endpoint, params)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

// getPage fetches one page and returns the URL of the next page from the Link
// header, or "" on the last page. Next-page URLs are used as given: v3 cursor
// URLs must carry no other query parameters.
func getPage(ctx context.Context, get getFunc, queryURL string, target any, rl *v2.RateLimitDescription) (string, error) {
	parsedURL, err := url.Parse(queryURL)
	if err != nil {
		return "", fmt.Errorf("cannot parse URL: %w", err)
	}

	resp, err := get(ctx, parsedURL, target, rl)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	link := &models.Link{}
	if err := link.UnmarshalText([]byte(resp.Header.Get("Link"))); err != nil {
		return "", fmt.Errorf("cannot parse Link header: %w", err)
	}
	return link.Next, nil
}

// getCollectionPage is getPage for an endpoint that lists a whole collection. A 404
// there means the route or base URL is wrong, not that the collection is empty, so
// it is reported as FailedPrecondition: a NotFound from a sync step would make
// ConductorOne treat everything not returned as deleted.
func getCollectionPage(ctx context.Context, get getFunc, queryURL string, target any, rl *v2.RateLimitDescription) (string, error) {
	next, err := getPage(ctx, get, queryURL, target, rl)
	if status.Code(err) == codes.NotFound {
		return "", uhttp.WrapErrors(codes.FailedPrecondition, "list endpoint not found", err)
	}
	return next, err
}

// nextOrCompleted turns an empty next-page URL into the RequestCompleted marker.
func nextOrCompleted(next string) string {
	if next == "" {
		return RequestCompleted
	}
	return next
}
