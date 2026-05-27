package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Client is the kube-fn API client.
type Client struct {
	baseURL    string
	token      string
	namespace  string
	httpClient *http.Client
}

// New returns a configured API client.
func New(baseURL, token, namespace string) *Client {
	return &Client{
		baseURL:   baseURL,
		token:     token,
		namespace: namespace,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// ─── Request / Response types ────────────────────────────────────────────────

type FunctionSummary struct {
	Name           string    `json:"name"`
	Namespace      string    `json:"namespace"`
	Runtime        string    `json:"runtime"`
	Status         string    `json:"status"`
	ReadyReplicas  int32     `json:"readyReplicas"`
	URL            string    `json:"url"`
	CurrentRevision string   `json:"currentRevision"`
	Age            time.Time `json:"createdAt"`
}

type FunctionDetail struct {
	FunctionSummary
	Handler          string            `json:"handler"`
	Image            string            `json:"image"`
	Env              map[string]string `json:"env"`
	MinReplicas      int32             `json:"minReplicas"`
	MaxReplicas      int32             `json:"maxReplicas"`
	ScaleToZero      bool              `json:"scaleToZero"`
	Timeout          int32             `json:"timeout"`
	Traffic          []TrafficEntry    `json:"traffic"`
	RecentEvents     []Event           `json:"recentEvents"`
	PreviousRevision string            `json:"previousRevision"`
}

type TrafficEntry struct {
	RevisionName string `json:"revisionName"`
	Weight       int32  `json:"weight"`
}

type Event struct {
	Type    string    `json:"type"`
	Reason  string    `json:"reason"`
	Message string    `json:"message"`
	Time    time.Time `json:"time"`
	Count   int32     `json:"count"`
}

type RevisionSummary struct {
	Name          string    `json:"name"`
	RevisionNumber int64    `json:"revisionNumber"`
	Image         string    `json:"image"`
	TrafficWeight int32     `json:"trafficWeight"`
	Phase         string    `json:"phase"`
	ReadyReplicas int32     `json:"readyReplicas"`
	CreatedAt     time.Time `json:"createdAt"`
}

type CreateFunctionRequest struct {
	Name       string            `json:"name"`
	Namespace  string            `json:"namespace"`
	Runtime    string            `json:"runtime"`
	Handler    string            `json:"handler"`
	Image      string            `json:"image,omitempty"`
	Env        map[string]string `json:"env,omitempty"`
	MinReplicas int32            `json:"minReplicas"`
	MaxReplicas int32            `json:"maxReplicas"`
	ScaleToZero bool             `json:"scaleToZero"`
	Timeout    int32             `json:"timeout"`
	MemoryMi   int32             `json:"memoryMi"`
	CPUm       int32             `json:"cpuMillicores"`
}

type ScaleRequest struct {
	MinReplicas int32 `json:"minReplicas"`
	MaxReplicas int32 `json:"maxReplicas"`
}

type RollbackRequest struct {
	RevisionName string `json:"revisionName,omitempty"`
}

type BuildCreateRequest struct {
	FunctionName string            `json:"functionName"`
	Namespace    string            `json:"namespace"`
	Runtime      string            `json:"runtime"`
	Handler      string            `json:"handler"`
	Builder      string            `json:"builder"`
	BuildArgs    map[string]string `json:"buildArgs,omitempty"`
	NoCache      bool              `json:"noCache"`
}

type BuildStatus struct {
	ID          string    `json:"id"`
	Phase       string    `json:"phase"`
	ImageURI    string    `json:"imageURI,omitempty"`
	ImageDigest string    `json:"imageDigest,omitempty"`
	Message     string    `json:"message,omitempty"`
	StartedAt   time.Time `json:"startedAt"`
	CompletedAt time.Time `json:"completedAt,omitempty"`
}

type apiError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Details string `json:"details,omitempty"`
}

func (e *apiError) Error() string {
	if e.Details != "" {
		return fmt.Sprintf("API error %d: %s (%s)", e.Code, e.Message, e.Details)
	}
	return fmt.Sprintf("API error %d: %s", e.Code, e.Message)
}

// LogOptions configures log streaming.
type LogOptions struct {
	TailLines  int64
	Follow     bool
	Since      time.Duration
	Timestamps bool
	Revision   string
	Pod        string
}

// ─── HTTP helpers ─────────────────────────────────────────────────────────────

func (c *Client) do(ctx context.Context, method, path string, body interface{}) (*http.Response, error) {
	var bodyReader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request to %s %s: %w", method, path, err)
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		var apiErr apiError
		if err := json.NewDecoder(resp.Body).Decode(&apiErr); err != nil {
			apiErr = apiError{Code: resp.StatusCode, Message: resp.Status}
		}
		return nil, &apiErr
	}
	return resp, nil
}

func (c *Client) get(ctx context.Context, path string, out interface{}) error {
	resp, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(resp.Body).Decode(out)
}

func (c *Client) post(ctx context.Context, path string, body, out interface{}) error {
	resp, err := c.do(ctx, http.MethodPost, path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func (c *Client) put(ctx context.Context, path string, body, out interface{}) error {
	resp, err := c.do(ctx, http.MethodPut, path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func (c *Client) delete(ctx context.Context, path string) error {
	resp, err := c.do(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

func (c *Client) nsPath(suffix string) string {
	return fmt.Sprintf("/v1/namespaces/%s%s", c.namespace, suffix)
}

// ─── Function API ─────────────────────────────────────────────────────────────

func (c *Client) ListFunctions(ctx context.Context) ([]FunctionSummary, error) {
	var result []FunctionSummary
	return result, c.get(ctx, c.nsPath("/functions"), &result)
}

func (c *Client) GetFunction(ctx context.Context, name string) (*FunctionDetail, error) {
	var result FunctionDetail
	return &result, c.get(ctx, c.nsPath("/functions/"+name), &result)
}

func (c *Client) CreateFunction(ctx context.Context, req CreateFunctionRequest) (*FunctionSummary, error) {
	var result FunctionSummary
	return &result, c.post(ctx, c.nsPath("/functions"), req, &result)
}

func (c *Client) UpdateFunction(ctx context.Context, name string, req CreateFunctionRequest) (*FunctionSummary, error) {
	var result FunctionSummary
	return &result, c.put(ctx, c.nsPath("/functions/"+name), req, &result)
}

func (c *Client) DeleteFunction(ctx context.Context, name string) error {
	return c.delete(ctx, c.nsPath("/functions/"+name))
}

func (c *Client) ListRevisions(ctx context.Context, name string) ([]RevisionSummary, error) {
	var result []RevisionSummary
	return result, c.get(ctx, c.nsPath("/functions/"+name+"/revisions"), &result)
}

// ─── Log streaming ────────────────────────────────────────────────────────────

func (c *Client) StreamLogs(ctx context.Context, name string, opts LogOptions) (io.ReadCloser, error) {
	path := fmt.Sprintf("%s?tail=%d&follow=%v&timestamps=%v",
		c.nsPath("/functions/"+name+"/logs"),
		opts.TailLines, opts.Follow, opts.Timestamps)
	if opts.Since > 0 {
		path += fmt.Sprintf("&since=%s", opts.Since.String())
	}
	if opts.Revision != "" {
		path += "&revision=" + opts.Revision
	}
	if opts.Pod != "" {
		path += "&pod=" + opts.Pod
	}

	resp, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// ─── Events ───────────────────────────────────────────────────────────────────

func (c *Client) ListEvents(ctx context.Context, name string) ([]Event, error) {
	var result []Event
	return result, c.get(ctx, c.nsPath("/functions/"+name+"/events"), &result)
}

// ─── Scaling ──────────────────────────────────────────────────────────────────

func (c *Client) Scale(ctx context.Context, name string, min, max int32) error {
	return c.post(ctx, c.nsPath("/functions/"+name+"/scale"), ScaleRequest{
		MinReplicas: min,
		MaxReplicas: max,
	}, nil)
}

func (c *Client) ScaleToZero(ctx context.Context, name string) error {
	return c.post(ctx, c.nsPath("/functions/"+name+"/scale"), ScaleRequest{
		MinReplicas: 0,
		MaxReplicas: 0,
	}, nil)
}

// ─── Rollback ─────────────────────────────────────────────────────────────────

func (c *Client) Rollback(ctx context.Context, name, revision string) (*FunctionSummary, error) {
	var result FunctionSummary
	return &result, c.post(ctx, c.nsPath("/functions/"+name+"/rollback"), RollbackRequest{
		RevisionName: revision,
	}, &result)
}

// ─── Builds ───────────────────────────────────────────────────────────────────

func (c *Client) CreateBuild(ctx context.Context, req BuildCreateRequest) (*BuildStatus, error) {
	var result BuildStatus
	return &result, c.post(ctx, "/v1/builds", req, &result)
}

func (c *Client) GetBuildStatus(ctx context.Context, buildID string) (*BuildStatus, error) {
	var result BuildStatus
	return &result, c.get(ctx, "/v1/builds/"+buildID, &result)
}

func (c *Client) StreamBuildLogs(ctx context.Context, buildID string) (io.ReadCloser, error) {
	resp, err := c.do(ctx, http.MethodGet, "/v1/builds/"+buildID+"/logs", nil)
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// UploadSource streams a source tarball to the API for a named build.
func (c *Client) UploadSource(ctx context.Context, buildID string, r io.Reader) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut,
		c.baseURL+"/v1/builds/"+buildID+"/source", r)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("upload failed: %s", resp.Status)
	}
	return nil
}
