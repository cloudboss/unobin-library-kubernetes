package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/release"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	config "github.com/cloudboss/unobin-library-kubernetes/config/helm"
	kubernetes "github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
	"github.com/cloudboss/unobin-library-kubernetes/internal/client"
	helm "github.com/cloudboss/unobin-library-kubernetes/internal/helm"
)

func main() {
	if os.Getenv("VERIFY_PHASE") != "applied" {
		return
	}
	if err := verifyConfiguration(); err != nil {
		log.Fatal(err)
	}
	fmt.Println("ok: Helm configuration")
}

func verifyConfiguration() (result error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	api, err := client.New(nil)
	if err != nil {
		return err
	}
	var namespaces []string
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		for _, namespace := range namespaces {
			result = errors.Join(result, api.CoreV1().Namespaces().Delete(
				ctx, namespace, metav1.DeleteOptions{}))
		}
	}()
	for range 2 {
		namespace, err := api.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{GenerateName: "unobin-helm-"},
		}, metav1.CreateOptions{})
		if err != nil {
			return err
		}
		namespaces = append(namespaces, namespace.Name)
	}
	raw, err := clientcmd.NewDefaultClientConfigLoadingRules().Load()
	if err != nil {
		return err
	}
	selected := raw.Contexts[raw.CurrentContext]
	if selected == nil {
		return fmt.Errorf("test kubeconfig has no current context")
	}
	raw.Contexts["helm-selected"] = selected.DeepCopy()
	raw.Contexts["helm-selected"].Namespace = namespaces[1]
	raw.Clusters["helm-wrong"] = &clientcmdapi.Cluster{Server: "https://127.0.0.1:1"}
	raw.Contexts["helm-wrong"] = &clientcmdapi.Context{Cluster: "helm-wrong"}
	raw.CurrentContext = "helm-wrong"
	path := filepath.Join(os.Getenv("VERIFY_BUILD_DIR"), "helm-kubeconfig")
	if err := clientcmd.WriteToFile(*raw, path); err != nil {
		return err
	}
	kube := &kubernetes.Configuration{Kubeconfig: &path, CurrentContext: new("helm-selected")}
	registry := filepath.Join(os.Getenv("VERIFY_BUILD_DIR"), "registry.json")
	repository := filepath.Join(os.Getenv("VERIFY_BUILD_DIR"), "repositories.yaml")
	cache := filepath.Join(os.Getenv("VERIFY_BUILD_DIR"), "repository")
	first, err := helm.NewClient(&config.Configuration{
		Kubernetes: kube, HelmDriver: new("secret"), Namespace: new(namespaces[0]),
		RegistryConfigPath: &registry, RepositoryConfigPath: &repository, RepositoryCache: &cache,
	}, "")
	if err != nil {
		return err
	}
	second, err := helm.NewClient(&config.Configuration{
		Kubernetes: kube, HelmDriver: new("configmap"), Namespace: new(namespaces[1]),
		RegistryConfigPath: &registry, RepositoryConfigPath: &repository, RepositoryCache: &cache,
	}, "")
	if err != nil {
		return err
	}
	if kube.Namespace != nil {
		return fmt.Errorf("helm changed the shared Kubernetes configuration")
	}
	for i, c := range []*helm.Client{first, second} {
		if c.Namespace != namespaces[i] {
			return fmt.Errorf("helm selected the wrong namespace for alias %d", i)
		}
		if err := verifyAlias(c); err != nil {
			return fmt.Errorf("helm alias %d: %w", i, err)
		}
	}
	return verifySharedCompileFixture()
}

func verifySharedCompileFixture() error {
	unobin := os.Getenv("UNOBIN")
	if unobin == "" {
		return nil
	}
	repoRoot, err := filepath.Abs("../../../../..")
	if err != nil {
		return err
	}
	fixture := filepath.Join(repoRoot, "tests", "compile", "library-configuration")
	outDir := filepath.Join(os.Getenv("VERIFY_BUILD_DIR"), "compile-library-configuration")
	cmd := exec.Command(unobin, "compile", "-p", fixture, "-o", outDir,
		"--name", "library-configuration",
		"--replace-go-module", "github.com/cloudboss/unobin-library-kubernetes="+repoRoot,
		"--build")
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("compile shared configuration fixture: %w\n%s", err, output)
	}
	return nil
}

func verifyAlias(c *helm.Client) (result error) {
	discovery, err := c.Getter.ToDiscoveryClient()
	if err != nil {
		return err
	}
	if _, err := discovery.ServerVersion(); err != nil {
		return err
	}
	mapper, err := c.Getter.ToRESTMapper()
	if err != nil {
		return err
	}
	mapping, err := mapper.RESTMapping(schema.GroupKind{Kind: "ConfigMap"}, "v1")
	if err != nil {
		return err
	}
	if mapping.Resource.Resource != "configmaps" {
		return fmt.Errorf("helm mapped ConfigMap to the wrong resource")
	}
	raw, err := c.Getter.ToRawKubeConfigLoader().RawConfig()
	if err != nil {
		return err
	}
	if raw.Contexts[raw.CurrentContext].Namespace != c.Namespace {
		return fmt.Errorf("helm raw kubeconfig selected the wrong namespace")
	}
	configuration, err := c.ActionConfiguration()
	if err != nil {
		return err
	}
	stored := &release.Release{
		Name: "configuration", Namespace: c.Namespace, Version: 1,
		Info: &release.Info{Status: release.StatusDeployed},
		Chart: &chart.Chart{Metadata: &chart.Metadata{
			Name: "configuration", Version: "0.1.0",
		}},
		Config: map[string]any{"alias": c.Namespace},
	}
	if err := configuration.Releases.Create(stored); err != nil {
		return err
	}
	defer func() {
		_, err := configuration.Releases.Delete(stored.Name, stored.Version)
		result = errors.Join(result, err)
	}()
	read, err := action.NewGet(configuration).Run(stored.Name)
	if err != nil {
		return err
	}
	if read.Namespace != c.Namespace || read.Config["alias"] != c.Namespace {
		return fmt.Errorf("helm read a release from another alias")
	}
	stored.Config["value"] = "updated"
	if err := configuration.Releases.Update(stored); err != nil {
		return err
	}
	fresh, err := c.ActionConfiguration()
	if err != nil {
		return err
	}
	read, err = action.NewGet(fresh).Run(stored.Name)
	if err != nil {
		return err
	}
	if read.Config["value"] != "updated" || read.Config["alias"] != c.Namespace {
		return fmt.Errorf("helm did not persist the updated release through its storage driver")
	}
	return nil
}
