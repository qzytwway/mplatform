package helmutil

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/qzytwway/mplatform/pkg/model"
	"github.com/stretchr/testify/require"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	chartutil "helm.sh/helm/v4/pkg/chart/v2/util"
	"helm.sh/helm/v4/pkg/getter"
	"helm.sh/helm/v4/pkg/registry"
	repo "helm.sh/helm/v4/pkg/repo/v1"
)

func TestLoadRepositoryArchiveFromRepository(t *testing.T) {
	// Serve a one-chart repository locally; an empty base URL keeps the
	// index's chart URL relative, so LoadRepositoryArchive has to resolve it.
	dir := t.TempDir()
	_, err := chartutil.Save(&chart.Chart{
		Metadata: &chart.Metadata{APIVersion: chart.APIVersionV2, Name: "mplatform", Version: "1.2.3"},
	}, dir)
	require.NoError(t, err)
	index, err := repo.IndexDirectory(dir, "")
	require.NoError(t, err)
	require.NoError(t, index.WriteFile(filepath.Join(dir, "index.yaml"), 0o644))
	server := httptest.NewServer(http.FileServer(http.Dir(dir)))
	defer server.Close()

	repository := model.HelmRepository{
		Name: "mplatform",
		URL:  server.URL,
	}
	chartRepository, err := repo.NewChartRepository(&repo.Entry{
		Name: repository.Name,
		URL:  repository.URL,
	}, getter.Getters())
	require.NoError(t, err)
	chartRepository.CachePath = t.TempDir()

	indexPath, err := chartRepository.DownloadIndexFile()
	require.NoError(t, err)
	indexFile, err := repo.LoadIndexFile(indexPath)
	require.NoError(t, err)

	entries := indexFile.Entries["mplatform"]
	require.NotEmpty(t, entries)

	loadedChart, err := LoadRepositoryArchive(repository, entries[0])
	require.NoError(t, err)
	require.Equal(t, "mplatform", loadedChart.Metadata.Name)
	require.Equal(t, entries[0].Version, loadedChart.Metadata.Version)
}

const ociManifestMediaType = "application/vnd.oci.image.manifest.v1+json"

// newFakeOCIRegistry serves the mplatform chart, version 1.2.3, at
// <server>/charts/mplatform: only the tag list, manifest and blobs helm pulls.
func newFakeOCIRegistry(t *testing.T) *httptest.Server {
	t.Helper()
	metadata := &chart.Metadata{APIVersion: chart.APIVersionV2, Name: "mplatform", Version: "1.2.3"}
	archivePath, err := chartutil.Save(&chart.Chart{Metadata: metadata}, t.TempDir())
	require.NoError(t, err)
	archive, err := os.ReadFile(archivePath)
	require.NoError(t, err)
	config, err := json.Marshal(metadata)
	require.NoError(t, err)

	digest := func(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }
	descriptor := func(mediaType string, data []byte) map[string]any {
		return map[string]any{"mediaType": mediaType, "digest": digest(data), "size": len(data)}
	}
	manifest, err := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     ociManifestMediaType,
		"config":        descriptor(registry.ConfigMediaType, config),
		"layers":        []any{descriptor(registry.ChartLayerMediaType, archive)},
	})
	require.NoError(t, err)

	type content struct {
		mediaType string
		data      []byte
	}
	const prefix = "/v2/charts/mplatform/"
	contents := map[string]content{
		prefix + "tags/list":                {"application/json", []byte(`{"name":"charts/mplatform","tags":["1.2.3"]}`)},
		prefix + "manifests/1.2.3":          {ociManifestMediaType, manifest},
		prefix + "blobs/" + digest(config):  {registry.ConfigMediaType, config},
		prefix + "blobs/" + digest(archive): {registry.ChartLayerMediaType, archive},
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, ok := contents[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", c.mediaType)
		w.Header().Set("Content-Length", strconv.Itoa(len(c.data)))
		w.Header().Set("Docker-Content-Digest", digest(c.data))
		_, _ = w.Write(c.data)
	}))
}

func TestLoadArchiveFromOCIRepository(t *testing.T) {
	server := newFakeOCIRegistry(t)
	defer server.Close()
	// LoadArchive speaks plain HTTP only to a repository that opts in.
	repository := &model.HelmRepository{
		URL:       "oci://" + strings.TrimPrefix(server.URL, "http://") + "/charts/mplatform",
		PlainHTTP: true,
	}

	loadedChart, err := LoadArchive(repository.URL, repository)
	require.NoError(t, err)
	require.Equal(t, "mplatform", loadedChart.Metadata.Name)
	require.NotEmpty(t, loadedChart.Metadata.Version)
}
