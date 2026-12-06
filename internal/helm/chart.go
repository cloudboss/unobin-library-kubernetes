package helm

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/downloader"
	"helm.sh/helm/v3/pkg/getter"
	"helm.sh/helm/v3/pkg/helmpath"
	"helm.sh/helm/v3/pkg/registry"
	"helm.sh/helm/v3/pkg/repo"
	"sigs.k8s.io/yaml"
)

type ChartOptions struct {
	Chart                 string
	Repository            *string
	Version               *string
	RepositoryCAFile      *string
	RepositoryCertFile    *string
	RepositoryKeyFile     *string
	RepositoryUsername    *string
	RepositoryPassword    *string `ub:",sensitive"`
	Keyring               *string
	Devel                 *bool
	PassCredentials       *bool
	Verify                *bool
	DependencyUpdate      *bool
	PlainHTTP             *bool
	InsecureSkipTLSVerify *bool
}

const chartHTTPTimeout = 2 * time.Minute

var chartPathLocks sync.Map

func lockPath(target string) func() {
	key := filepath.Clean(target)
	lock, _ := chartPathLocks.LoadOrStore(key, &sync.Mutex{})
	mu := lock.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func PrepareChart(
	client *Client, configuration *action.Configuration, options ChartOptions,
) (*chart.Chart, string, error) {
	secrets := chartSecrets(options)
	if options.Keyring == nil && deref(options.Verify) {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, "", redactError("resolve Helm keyring home", err, secrets...)
		}
		options.Keyring = new(filepath.Join(home, ".gnupg", "pubring.gpg"))
	}
	name, pathOptions := chartRequest(options)
	if unsupportedSource(name) || unsupportedSource(pathOptions.RepoURL) {
		return nil, "", fmt.Errorf(
			"unsupported Helm chart source scheme; use local paths, HTTP(S), or OCI",
		)
	}
	registryPrepared := false
	if registry.IsOCI(name) {
		registryClient, closeRegistry, err := chartRegistry(client, options)
		if err != nil {
			return nil, "", redactError("prepare Helm chart registry", err, secrets...)
		}
		defer closeRegistry()
		configuration.RegistryClient = registryClient
		registryPrepared = true
	}
	chartPath, err := locateChart(client, configuration, name, pathOptions)
	if err != nil {
		return nil, "", redactError("acquire Helm chart", err, secrets...)
	}
	loaded, err := loader.Load(chartPath)
	if err != nil {
		return nil, "", redactError("load Helm chart", err, secrets...)
	}
	if err := action.CheckDependencies(loaded, loaded.Metadata.Dependencies); err != nil {
		if !deref(options.DependencyUpdate) {
			return nil, "", redactError("check Helm chart dependencies", err, secrets...)
		}
		info, statErr := os.Stat(chartPath)
		if statErr != nil || !info.IsDir() {
			return nil, "", fmt.Errorf("helm dependency-update requires a chart directory")
		}
		hasOCI := false
		for _, dependency := range loaded.Metadata.Dependencies {
			if strings.HasPrefix(dependency.Repository, "file://") ||
				strings.HasPrefix(dependency.Repository, "alias:") {
				continue
			}
			if unsupportedSource(dependency.Repository) {
				return nil, "", fmt.Errorf("unsupported Helm dependency source scheme")
			}
			if registry.IsOCI(dependency.Repository) {
				hasOCI = true
			}
		}
		if hasOCI && !registryPrepared {
			registryClient, closeRegistry, err := chartRegistry(client, options)
			if err != nil {
				return nil, "", redactError("prepare Helm chart registry", err, secrets...)
			}
			defer closeRegistry()
			configuration.RegistryClient = registryClient
		}
		unlockChart := lockPath(chartPath)
		defer unlockChart()
		loaded, err = loader.Load(chartPath)
		if err != nil {
			return nil, "", redactError("load Helm chart", err, secrets...)
		}
		if err := action.CheckDependencies(loaded, loaded.Metadata.Dependencies); err != nil {
			unlockCache := lockPath(client.Settings.RepositoryCache)
			cache, err := prepareRepositoryCache(client, "", true)
			unlockCache()
			if err != nil {
				return nil, "", redactError("read Helm repository indexes", err, secrets...)
			}
			defer func() { _ = os.RemoveAll(cache.path) }()
			manager := downloader.Manager{
				Out: io.Discard, ChartPath: chartPath, Keyring: pathOptions.Keyring,
				Getters: chartGetters(), RegistryClient: configuration.RegistryClient,
				RepositoryConfig: client.Settings.RepositoryConfig,
				RepositoryCache:  cache.path,
			}
			updateErr := manager.Update()
			unlockCache = lockPath(client.Settings.RepositoryCache)
			cacheErr := cache.persist(client.Settings.RepositoryCache)
			unlockCache()
			if err := errors.Join(updateErr, cacheErr); err != nil {
				return nil, "", redactError("update Helm chart dependencies", err, secrets...)
			}
			loaded, err = loader.Load(chartPath)
			if err != nil {
				return nil, "", redactError("reload Helm chart", err, secrets...)
			}
		}
	}
	if loaded.Metadata.Type != "" && loaded.Metadata.Type != "application" {
		return nil, "", fmt.Errorf("helm chart must be an application chart")
	}
	return loaded, chartPath, nil
}

func chartRequest(options ChartOptions) (string, action.ChartPathOptions) {
	version := deref(options.Version)
	if version == "" && deref(options.Devel) {
		version = ">0.0.0-0"
	}
	result := action.ChartPathOptions{
		Version: strings.TrimSpace(version), RepoURL: deref(options.Repository),
		CaFile: deref(options.RepositoryCAFile), CertFile: deref(options.RepositoryCertFile),
		KeyFile: deref(options.RepositoryKeyFile), Username: deref(options.RepositoryUsername),
		Password: deref(options.RepositoryPassword), PassCredentialsAll: deref(options.PassCredentials),
		Verify: deref(options.Verify), Keyring: deref(options.Keyring),
		PlainHTTP:             deref(options.PlainHTTP),
		InsecureSkipTLSverify: deref(options.InsecureSkipTLSVerify),
	}
	name := options.Chart
	if !registry.IsOCI(name) {
		name = strings.TrimSpace(name)
	}
	if _, err := os.Stat(name); err == nil {
		result.RepoURL = ""
		return name, result
	}
	if registry.IsOCI(result.RepoURL) {
		name = strings.TrimSuffix(result.RepoURL, "/") + "/" + name
		result.RepoURL = ""
	} else if result.RepoURL != "" {
		parsed, err := url.Parse(result.RepoURL)
		if err == nil && parsed.Scheme == "" {
			if !strings.Contains(name, "/") {
				name = result.RepoURL + "/" + name
			}
			result.RepoURL = ""
		}
	}
	return name, result
}

func locateChart(
	client *Client, configuration *action.Configuration, name string, options action.ChartPathOptions,
) (string, error) {
	if _, err := os.Stat(name); err == nil {
		path, err := filepath.Abs(name)
		if err != nil {
			return "", err
		}
		if options.Verify {
			if _, err := downloader.VerifyChart(path, options.Keyring); err != nil {
				return "", err
			}
		}
		return path, nil
	}
	if filepath.IsAbs(name) || strings.HasPrefix(name, ".") {
		return "", fmt.Errorf("local chart path does not exist")
	}
	providers := chartGetters()
	user, password := options.Username, options.Password
	explicitRepo := options.RepoURL != ""
	if explicitRepo {
		resolved, err := repositoryChartURL(client, name, options)
		if err != nil {
			return "", err
		}
		origin, err := url.Parse(options.RepoURL)
		if err != nil {
			return "", err
		}
		destination, err := url.Parse(resolved)
		if err != nil {
			return "", err
		}
		if !options.PassCredentialsAll &&
			(origin.Scheme != destination.Scheme || origin.Host != destination.Host) {
			user, password = "", ""
		}
		name = resolved
	}
	unlockCache := lockPath(client.Settings.RepositoryCache)
	defer unlockCache()
	download := downloader.ChartDownloader{
		Out: io.Discard, Keyring: options.Keyring, Getters: providers,
		Options: []getter.Option{
			getter.WithTimeout(chartHTTPTimeout),
			getter.WithPassCredentialsAll(options.PassCredentialsAll),
			getter.WithTLSClientConfig(options.CertFile, options.KeyFile, options.CaFile),
			getter.WithInsecureSkipVerifyTLS(options.InsecureSkipTLSverify),
			getter.WithPlainHTTP(options.PlainHTTP),
			getter.WithBasicAuth(user, password),
		},
		RepositoryConfig: client.Settings.RepositoryConfig,
		RepositoryCache:  client.Settings.RepositoryCache,
		RegistryClient:   configuration.RegistryClient,
	}
	if explicitRepo {
		download.RepositoryConfig = ""
	}
	if registry.IsOCI(name) {
		download.Options = append(
			download.Options, getter.WithRegistryClient(configuration.RegistryClient),
		)
	} else if !explicitRepo {
		cache, err := prepareRepositoryCache(client, name, false)
		if err != nil {
			return "", err
		}
		defer func() { _ = os.RemoveAll(cache.path) }()
		download.RepositoryCache = cache.path
	}
	if options.Verify {
		download.Verify = downloader.VerifyAlways
	}
	if err := os.MkdirAll(client.Settings.RepositoryCache, 0755); err != nil {
		return "", err
	}
	downloaded, _, err := download.DownloadTo(name, options.Version, client.Settings.RepositoryCache)
	if err != nil {
		return "", err
	}
	return filepath.Abs(downloaded)
}

func chartRegistry(client *Client, options ChartOptions) (*registry.Client, func(), error) {
	tlsConfig := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: deref(options.InsecureSkipTLSVerify),
	}
	cert, key := deref(options.RepositoryCertFile), deref(options.RepositoryKeyFile)
	if cert != "" || key != "" {
		pair, err := tls.LoadX509KeyPair(cert, key)
		if err != nil {
			return nil, nil, err
		}
		tlsConfig.Certificates = []tls.Certificate{pair}
	}
	if ca := deref(options.RepositoryCAFile); ca != "" {
		data, err := os.ReadFile(ca)
		if err != nil {
			return nil, nil, err
		}
		tlsConfig.RootCAs = x509.NewCertPool()
		if !tlsConfig.RootCAs.AppendCertsFromPEM(data) {
			return nil, nil, fmt.Errorf("invalid Helm repository CA")
		}
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = tlsConfig
	transport.Proxy = http.ProxyFromEnvironment
	clientOptions := []registry.ClientOption{
		registry.ClientOptWriter(io.Discard),
		registry.ClientOptCredentialsFile(client.Settings.RegistryConfig),
		registry.ClientOptBasicAuth(
			deref(options.RepositoryUsername), deref(options.RepositoryPassword),
		),
		registry.ClientOptHTTPClient(&http.Client{
			Transport: transport, Timeout: chartHTTPTimeout,
		}),
	}
	if deref(options.PlainHTTP) {
		clientOptions = append(clientOptions, registry.ClientOptPlainHTTP())
	}
	reg, err := registry.NewClient(clientOptions...)
	if err != nil {
		transport.CloseIdleConnections()
		return nil, nil, err
	}
	return reg, transport.CloseIdleConnections, nil
}

func repositoryChartURL(
	client *Client, name string, options action.ChartPathOptions,
) (string, error) {
	if err := os.MkdirAll(client.Settings.RepositoryCache, 0755); err != nil {
		return "", err
	}
	cache, err := os.MkdirTemp(client.Settings.RepositoryCache, "chart-index-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(cache) }()
	repository, err := repo.NewChartRepository(&repo.Entry{
		Name: "chart", URL: options.RepoURL,
		Username: options.Username, Password: options.Password,
		CertFile: options.CertFile, KeyFile: options.KeyFile, CAFile: options.CaFile,
		InsecureSkipTLSverify: options.InsecureSkipTLSverify,
		PassCredentialsAll:    options.PassCredentialsAll,
	}, chartGetters())
	if err != nil {
		return "", err
	}
	repository.CachePath = cache
	path, err := repository.DownloadIndexFile()
	if err != nil {
		return "", err
	}
	index, err := repo.LoadIndexFile(path)
	if err != nil {
		return "", err
	}
	version, err := index.Get(name, options.Version)
	if err != nil {
		return "", err
	}
	if len(version.URLs) == 0 {
		return "", fmt.Errorf("helm chart has no downloadable URLs")
	}
	return repo.ResolveReferenceURL(options.RepoURL, version.URLs[0])
}

type repositoryGetter struct {
	getter.Getter
}

func (g *repositoryGetter) Get(href string, options ...getter.Option) (*bytes.Buffer, error) {
	data, err := g.Getter.Get(href, options...)
	if err != nil {
		return nil, err
	}
	if bytes.HasPrefix(data.Bytes(), []byte{0x1f, 0x8b}) {
		return data, nil
	}
	parsed, err := url.Parse(href)
	if err != nil {
		return nil, err
	}
	if path.Base(parsed.Path) == "index.yaml" {
		index, err := prepareRepositoryIndex(data.Bytes())
		if err != nil {
			return nil, err
		}
		prepared, err := yaml.Marshal(index)
		if err != nil {
			return nil, err
		}
		return bytes.NewBuffer(prepared), nil
	}
	return data, nil
}

func chartGetters() getter.Providers {
	providers := getter.Getters()
	for index := range providers {
		constructor := providers[index].New
		providers[index].New = func(options ...getter.Option) (getter.Getter, error) {
			withTimeout := append([]getter.Option{getter.WithTimeout(chartHTTPTimeout)}, options...)
			backend, err := constructor(withTimeout...)
			if err != nil {
				return nil, err
			}
			return &repositoryGetter{Getter: backend}, nil
		}
	}
	return providers
}

func prepareRepositoryIndex(data []byte) (*repo.IndexFile, error) {
	index := &repo.IndexFile{}
	if len(data) == 0 {
		return nil, repo.ErrEmptyIndexYaml
	}
	var err error
	if json.Valid(data) {
		err = json.Unmarshal(data, index)
	} else {
		err = yaml.UnmarshalStrict(data, index)
	}
	if err != nil {
		return nil, err
	}
	for name, versions := range index.Entries {
		valid := versions[:0]
		for _, version := range versions {
			if version == nil {
				continue
			}
			if version.Metadata == nil {
				version.Metadata = &chart.Metadata{}
			}
			if version.APIVersion == "" {
				version.APIVersion = chart.APIVersionV1
			}
			if err := version.Validate(); err != nil {
				validation, ok := err.(chart.ValidationError)
				if !ok || !strings.HasPrefix(validation.Error(),
					"validation: more than one dependency with name or alias") {
					continue
				}
			}
			valid = append(valid, version)
		}
		index.Entries[name] = valid
	}
	index.SortEntries()
	if index.APIVersion == "" {
		return nil, repo.ErrNoAPIVersion
	}
	return index, nil
}

type preparedRepositoryCache struct {
	path    string
	initial map[string][]byte
}

func prepareRepositoryCache(
	client *Client, reference string, refresh bool,
) (*preparedRepositoryCache, error) {
	if err := os.MkdirAll(client.Settings.RepositoryCache, 0755); err != nil {
		return nil, err
	}
	path, err := os.MkdirTemp(client.Settings.RepositoryCache, "prepared-indexes-")
	if err != nil {
		return nil, err
	}
	cache := &preparedRepositoryCache{path: path, initial: map[string][]byte{}}
	prepared := false
	defer func() {
		if !prepared {
			_ = os.RemoveAll(path)
		}
	}()
	repositories, err := repo.LoadFile(client.Settings.RepositoryConfig)
	if errors.Is(err, os.ErrNotExist) {
		prepared = true
		return cache, nil
	}
	if err != nil {
		return nil, err
	}
	parsed, err := url.Parse(reference)
	if err != nil {
		return nil, err
	}
	direct := parsed.IsAbs() && parsed.Host != "" && parsed.Path != ""
	named := strings.SplitN(parsed.Path, "/", 2)[0]
	for _, entry := range repositories.Repositories {
		if !refresh && !direct && entry.Name != named {
			continue
		}
		if !refresh {
			if _, err := repo.NewChartRepository(entry, chartGetters()); err != nil {
				return nil, err
			}
		}
		filename := helmpath.CacheIndexFile(entry.Name)
		data, err := os.ReadFile(filepath.Join(client.Settings.RepositoryCache, filename))
		if refresh && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil && !refresh {
			return nil, err
		}
		index, indexErr := prepareRepositoryIndex(data)
		if indexErr != nil && !refresh {
			return nil, indexErr
		}
		// Empty placeholders let refresh repair invalid indexes without Helm metadata logging.
		data = nil
		if indexErr == nil {
			data, err = yaml.Marshal(index)
			if err != nil {
				return nil, err
			}
		}
		if err := os.WriteFile(filepath.Join(cache.path, filename), data, 0600); err != nil {
			return nil, err
		}
		cache.initial[filename] = data
		if !refresh && !direct {
			break
		}
		if direct {
			for _, versions := range index.Entries {
				for _, version := range versions {
					for _, chartURL := range version.URLs {
						if sameChartURL(reference, chartURL) {
							prepared = true
							return cache, nil
						}
					}
				}
			}
		}
	}
	prepared = true
	return cache, nil
}

func (cache *preparedRepositoryCache) persist(destination string) error {
	entries, err := os.ReadDir(cache.path)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(cache.path, entry.Name()))
		if err != nil {
			return err
		}
		if initial, ok := cache.initial[entry.Name()]; ok && bytes.Equal(initial, data) {
			continue
		}
		if err := os.WriteFile(filepath.Join(destination, entry.Name()), data, 0644); err != nil {
			return err
		}
	}
	return nil
}

func sameChartURL(left, right string) bool {
	first, err := url.Parse(left)
	if err != nil {
		return filepath.Clean(left) == filepath.Clean(right)
	}
	second, err := url.Parse(right)
	if err != nil {
		return false
	}
	for _, parsed := range []*url.URL{first, second} {
		if parsed.Path == "" {
			parsed.Path = "/"
		}
		parsed.Path = filepath.Clean(parsed.Path)
	}
	return first.String() == second.String()
}

func unsupportedSource(reference string) bool {
	parsed, err := url.Parse(reference)
	if err != nil {
		return false
	}
	switch parsed.Scheme {
	case "", "http", "https", "oci":
		return false
	default:
		return true
	}
}
