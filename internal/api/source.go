package api

import (
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
)

// SourceUpload describes a project after its source was uploaded.
type SourceUpload struct {
	SHA               string  `json:"sha"`
	Files             int     `json:"files"`
	Bytes             int64   `json:"bytes"`
	Language          *string `json:"language"`
	Framework         *string `json:"framework"`
	HasDockerfile     bool    `json:"has_dockerfile"`
	Port              int     `json:"port"`
	UnsupportedReason *string `json:"unsupported_reason"`
}

// UsesUploadedSource reports whether a service builds from UploadSource.
func (s *Service) UsesUploadedSource() bool {
	return strings.Contains(s.RepoURL, "/api/source/")
}

// UploadSource replaces a service's source with the tar.gz that write produces.
func UploadSource(c *Client, serviceID, message string, write func(io.Writer) error) (*SourceUpload, error) {
	pr, pw := io.Pipe()
	form := multipart.NewWriter(pw)
	go func() {
		err := form.WriteField("message", message)
		if err == nil {
			var part io.Writer
			if part, err = form.CreateFormFile("archive", "source.tar.gz"); err == nil {
				err = write(part)
			}
		}
		if err == nil {
			err = form.Close()
		}
		pw.CloseWithError(err)
	}()
	defer pr.Close() // unblocks the writer if the request ends early

	req, err := http.NewRequest(http.MethodPost, c.BaseURL+"/api/services/"+serviceID+"/source", pr)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}
	c.setHeaders(req)
	req.Header.Set("Content-Type", form.FormDataContentType())

	// Uploads can take longer than the timeout for ordinary calls.
	httpClient := *c.HTTPClient
	httpClient.Timeout = 10 * time.Minute
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, wrapNetworkError(req.Context(), "upload failed", c.BaseURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, parseAPIError(resp)
	}
	var result SourceUpload
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decoding response: %w", err)
	}
	return &result, nil
}
