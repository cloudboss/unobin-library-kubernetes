package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/cloudboss/unobin/pkg/encrypters"
	"github.com/cloudboss/unobin/pkg/runtime"
	"github.com/cloudboss/unobin/pkg/sdk/encrypt"
	"github.com/cloudboss/unobin/pkg/sdk/state"
	"github.com/cloudboss/unobin/pkg/state/local"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	config "github.com/cloudboss/unobin-library-kubernetes/config/helm"
	"github.com/cloudboss/unobin-library-kubernetes/internal/client"
	helm "github.com/cloudboss/unobin-library-kubernetes/internal/helm"
)

func main() {
	if err := verify(); err != nil {
		log.Fatal(err)
	}
}

func verify() error {
	build, stage := os.Getenv("VERIFY_BUILD_DIR"), os.Getenv("VERIFY_PHASE")
	if build == "" || (stage != "applied" && stage != "updated" && stage != "destroyed") {
		return fmt.Errorf("VERIFY_BUILD_DIR and a valid VERIFY_PHASE are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	helmClient, err := helm.NewClient(nil, "default")
	if err != nil {
		return err
	}
	configuration, err := helmClient.ActionConfiguration()
	if err != nil {
		return err
	}
	if stage == "destroyed" {
		return verifyAbsent(ctx, configuration)
	}
	planName, configName, message := "plan.ubp", "config.ub", "initial"
	if stage == "updated" {
		planName, configName, message = "plan-update.ubp", "update/config.ub", "updated"
	}
	snapshot, err := factorySnapshot(build, planName, ".unobin/state")
	if err != nil {
		return err
	}
	var outputs struct{ Release helm.ReleaseResourceOutput }
	if err := runtime.Decode(&outputs, snapshot.Outputs); err != nil {
		return err
	}
	current, err := configuration.Releases.Last("unobin-release")
	if err != nil {
		return err
	}
	wantConfig := map[string]any{
		"message": message, "image": "registry.k8s.io/pause:3.9", "password": "integration-secret",
		"jobCompletes": true,
	}
	if current.Info.Status != release.StatusDeployed ||
		!reflect.DeepEqual(wantConfig, current.Config) {
		return fmt.Errorf("release did not deploy with the complete requested values")
	}
	if outputs.Release.Name != current.Name || outputs.Release.Namespace != current.Namespace ||
		outputs.Release.HelmDriver != "secret" || outputs.Release.Server == "" ||
		outputs.Release.Metadata.Revision != int64(current.Version) {
		return fmt.Errorf("compiled release identity or managed metadata differs from Helm history")
	}
	var metadata map[string]any
	if err := json.Unmarshal([]byte(outputs.Release.Metadata.Values), &metadata); err != nil {
		return err
	}
	wantConfig["password"] = "(sensitive value)"
	if !reflect.DeepEqual(wantConfig, metadata) {
		return fmt.Errorf("release metadata does not cloak sensitive values")
	}
	api, err := client.New(nil)
	if err != nil {
		return err
	}
	deployment, err := api.AppsV1().Deployments("default").Get(ctx, current.Name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if deployment.Status.AvailableReplicas != 1 {
		return fmt.Errorf("release returned before the deployment became available")
	}
	object, err := api.CoreV1().ConfigMaps("default").Get(ctx, current.Name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(map[string]string{"message": message}, object.Data) {
		return fmt.Errorf("release ConfigMap data differs from requested values")
	}
	_, err = api.BatchV1().Jobs("default").Get(ctx, current.Name+"-job", metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		return fmt.Errorf("successful hook job was not completed and removed: %v", err)
	}
	jobName := fmt.Sprintf("%s-regular-%d", current.Name, current.Version)
	job, err := api.BatchV1().Jobs("default").Get(ctx, jobName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if job.Status.Succeeded != 1 {
		return fmt.Errorf("release returned before regular Job %s completed", jobName)
	}
	if _, err := compiledPlan(build, configName, runtime.DecisionNoOp); err != nil {
		return err
	}
	if stage == "applied" {
		if err := verifyHistory(ctx, build, configName, configuration); err != nil {
			return err
		}
		if err := verifyFailedInstall(ctx, build, configuration); err != nil {
			return err
		}
		if err := verifyConfigMapKeepAndFailedDelete(ctx); err != nil {
			return err
		}
	}
	return nil
}

func verifyConfigMapKeepAndFailedDelete(ctx context.Context) (result error) {
	api, err := client.New(nil)
	if err != nil {
		return err
	}
	namespace := fmt.Sprintf("unobin-helm-cm-%d", time.Now().UnixNano())
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := api.CoreV1().Namespaces().Delete(cleanupCtx, namespace, metav1.DeleteOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			result = errors.Join(result, fmt.Errorf("delete temp namespace %s: %w", namespace, err))
		}
	}()
	cfg := &config.Configuration{HelmDriver: new("configmap")}
	resource := helm.ReleaseResource{
		Chart:           "testdata/charts/keep",
		Name:            "kept-release",
		Namespace:       &namespace,
		CreateNamespace: new(true),
		Timeout:         new(int64(60)),
	}
	created, err := resource.Create(ctx, cfg)
	if err != nil {
		return fmt.Errorf("create configmap-driver release: %w", err)
	}
	if created.HelmDriver != "configmap" || created.Namespace != namespace {
		return fmt.Errorf("unexpected configmap-driver release output: %+v", created)
	}
	if _, err := api.CoreV1().ConfigMaps(namespace).Get(
		ctx, "sh.helm.release.v1.kept-release.v1", metav1.GetOptions{},
	); err != nil {
		return fmt.Errorf("configmap release history missing: %w", err)
	}
	hc, err := helm.NewClient(cfg, namespace)
	if err != nil {
		return err
	}
	actions, err := hc.ActionConfiguration()
	if err != nil {
		return err
	}
	stored, err := actions.Releases.Last("kept-release")
	if err != nil {
		return err
	}
	stored.Info.Status = release.StatusFailed
	if err := actions.Releases.Update(stored); err != nil {
		return err
	}
	prior := runtime.Prior[
		helm.ReleaseResource, *helm.ReleaseResourceOutput, *config.Configuration,
	]{Inputs: resource, Outputs: created}
	if err := resource.Delete(ctx, cfg, prior); err != nil {
		return fmt.Errorf("delete failed configmap-driver release: %w", err)
	}
	if _, err := actions.Releases.Last("kept-release"); !errors.Is(err, driver.ErrReleaseNotFound) {
		return fmt.Errorf("deleted configmap release history still present: %v", err)
	}
	if _, err := api.CoreV1().ConfigMaps(namespace).Get(
		ctx, "kept-release-kept", metav1.GetOptions{},
	); err != nil {
		return fmt.Errorf("keep-policy ConfigMap was not retained after uninstall: %w", err)
	}
	return nil
}

func openPlan(path string) (*runtime.PlanFile, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return runtime.OpenPlan(context.Background(), body,
		func(context.Context, *runtime.StateRef) (encrypt.Encrypter, error) {
			return encrypters.Noop{}, nil
		})
}

func factorySnapshot(build, planName, statePath string) (*state.Snapshot, error) {
	plan, err := openPlan(filepath.Join(build, planName))
	if err != nil {
		return nil, err
	}
	store, err := local.NewStore(filepath.Join(build, statePath),
		plan.Factory.Name, plan.Stack, encrypters.Noop{})
	if err != nil {
		return nil, err
	}
	return store.Current(context.Background())
}

func factoryCommand(build string, args ...string) error {
	command := exec.Command(filepath.Join(build, "helm-release"), args...)
	command.Dir = build
	output, err := command.CombinedOutput()
	if strings.Contains(string(output), "integration-secret") {
		return fmt.Errorf("compiled Helm command printed a sensitive input")
	}
	if err != nil {
		return fmt.Errorf("compiled Helm release command %v: %w\n%s", args, err, output)
	}
	return nil
}

func compiledPlan(build, config string, want runtime.Decision) (*runtime.PlanFile, error) {
	if err := factoryCommand(build, "plan", "-c", config, "-o", "verification.ubp"); err != nil {
		return nil, err
	}
	plan, err := openPlan(filepath.Join(build, "verification.ubp"))
	if err != nil {
		return nil, err
	}
	for _, step := range plan.Steps {
		if step.Address == "resource.application" {
			if step.Decision != want {
				return nil, fmt.Errorf("compiled release decision %s, want %s", step.Decision, want)
			}
			return plan, nil
		}
	}
	return nil, fmt.Errorf("compiled release step is missing")
}

func verifyHistory(
	ctx context.Context, build, config string, configuration *action.Configuration,
) error {
	current, err := configuration.Releases.Last("unobin-release")
	if err != nil {
		return err
	}
	ch, err := loader.Load("testdata/charts/application")
	if err != nil {
		return err
	}
	ch.Templates = append(ch.Templates, &chart.File{
		Name: "templates/external.yaml", Data: []byte("# external chart content\n"),
	})
	upgrade := action.NewUpgrade(configuration)
	upgrade.Namespace, upgrade.Wait, upgrade.WaitForJobs = "default", true, true
	upgrade.Timeout = 2 * time.Minute
	external, err := upgrade.Run(current.Name, ch, map[string]any{
		"message": "external", "image": "registry.k8s.io/pause:3.9", "password": "integration-secret",
		"jobCompletes": true,
	})
	if err != nil {
		return err
	}
	if _, err := compiledPlan(build, config, runtime.DecisionUpdate); err != nil {
		return err
	}
	if err := factoryCommand(build, "apply", "--allow-unencrypted-plan",
		"verification.ubp"); err != nil {
		return err
	}
	rollback := action.NewRollback(configuration)
	rollback.Version, rollback.Wait, rollback.WaitForJobs = external.Version, true, true
	rollback.Timeout = 2 * time.Minute
	if err := rollback.Run(current.Name); err != nil {
		return err
	}
	if _, err := compiledPlan(build, config, runtime.DecisionUpdate); err != nil {
		return err
	}
	if err := factoryCommand(build, "apply", "--allow-unencrypted-plan",
		"verification.ubp"); err != nil {
		return err
	}
	current, err = configuration.Releases.Last(current.Name)
	if err != nil {
		return err
	}
	ch, err = loader.Load("testdata/charts/application")
	if err != nil {
		return err
	}
	if _, err := upgrade.Run(current.Name, ch, current.Config); err != nil {
		return err
	}
	if _, err := compiledPlan(build, config, runtime.DecisionNoOp); err != nil {
		return err
	}
	current, err = configuration.Releases.Last(current.Name)
	if err != nil {
		return err
	}
	current.Info.Notes, current.Info.Description = "external notes", "external description"
	current.Info.LastDeployed = current.Info.LastDeployed.AddDate(0, 0, 1)
	if err := configuration.Releases.Update(current); err != nil {
		return err
	}
	if _, err := compiledPlan(build, config, runtime.DecisionNoOp); err != nil {
		return err
	}
	api, err := client.New(nil)
	if err != nil {
		return err
	}
	maps := api.CoreV1().ConfigMaps("default")
	_, err = maps.Patch(ctx, current.Name, types.MergePatchType,
		[]byte(`{"data":{"message":"child-only-change"}}`), metav1.PatchOptions{})
	if err != nil {
		return err
	}
	if _, err := compiledPlan(build, config, runtime.DecisionNoOp); err != nil {
		return err
	}
	if err := maps.Delete(ctx, current.Name, metav1.DeleteOptions{}); err != nil {
		return err
	}
	_, err = compiledPlan(build, config, runtime.DecisionNoOp)
	return err
}

func verifyFailedInstall(
	ctx context.Context, build string, configuration *action.Configuration,
) (result error) {
	body, err := os.ReadFile("testdata/ub/failure.ub")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(build, "failure.ub"), body, 0o600); err != nil {
		return err
	}
	if err := factoryCommand(build, "pin", "-c", "failure.ub"); err != nil {
		return err
	}
	if err := factoryCommand(build, "plan", "-c", "failure.ub", "-o", "failure.ubp"); err != nil {
		return err
	}
	defer func() {
		uninstall := action.NewUninstall(configuration)
		uninstall.Wait, uninstall.Timeout = true, time.Minute
		_, err := uninstall.Run("unobin-release-failure")
		if err != nil && !errors.Is(err, driver.ErrReleaseNotFound) {
			result = errors.Join(result, fmt.Errorf("manual failed-install teardown: %w", err))
		}
	}()
	if err := factoryCommand(build, "apply", "--allow-unencrypted-plan",
		"failure.ubp"); err == nil {
		return fmt.Errorf("release with unfinished regular Job did not fail its Jobs wait")
	}
	failed, err := configuration.Releases.Last("unobin-release-failure")
	if err != nil {
		return err
	}
	if failed.Info.Status != release.StatusFailed {
		return fmt.Errorf("failed install did not retain failed history for manual resolution")
	}
	snapshot, err := factorySnapshot(build, "failure.ubp", ".unobin/failed-state")
	if err != nil && !errors.Is(err, state.ErrNoCurrent) {
		return err
	}
	if snapshot != nil && snapshot.Find("resource.application") != nil {
		return fmt.Errorf("failed create entered target state")
	}
	err = factoryCommand(build, "plan", "-c", "failure.ub", "-o", "failure-retry.ubp")
	if err != nil {
		return err
	}
	if err := factoryCommand(build, "apply", "--allow-unencrypted-plan",
		"failure-retry.ubp"); err == nil {
		return fmt.Errorf("occupied failed release was reused automatically")
	}
	api, err := client.New(nil)
	if err != nil {
		return err
	}
	deployment, err := api.AppsV1().Deployments("default").Get(ctx,
		"unobin-release-failure", metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("failed install was cleaned up automatically: %w", err)
	}
	if deployment.Status.AvailableReplicas != 1 {
		return fmt.Errorf("failed-install Deployment was not ready; Jobs wait is unproven")
	}
	object, err := api.CoreV1().ConfigMaps("default").Get(ctx,
		"unobin-release-failure", metav1.GetOptions{})
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(map[string]string{"message": "timeout"}, object.Data) {
		return fmt.Errorf("failed-install ConfigMap differs from requested values")
	}
	jobName := fmt.Sprintf("%s-regular-%d", failed.Name, failed.Version)
	job, err := api.BatchV1().Jobs("default").Get(ctx, jobName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if job.Status.Active != 1 || job.Status.Succeeded != 0 || job.Status.Failed != 0 {
		return fmt.Errorf("failed-install regular Job was not active and unfinished")
	}
	return nil
}

func verifyAbsent(ctx context.Context, configuration *action.Configuration) error {
	api, err := client.New(nil)
	if err != nil {
		return err
	}
	for _, name := range []string{"unobin-release", "unobin-release-failure"} {
		_, err := configuration.Releases.Last(name)
		if !errors.Is(err, driver.ErrReleaseNotFound) {
			return fmt.Errorf("release history %s remains or lookup failed: %v", name, err)
		}
		_, err = api.CoreV1().ConfigMaps("default").Get(ctx, name, metav1.GetOptions{})
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("release ConfigMap %s remains or lookup failed: %v", name, err)
		}
		_, err = api.AppsV1().Deployments("default").Get(ctx, name, metav1.GetOptions{})
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("release Deployment %s remains or lookup failed: %v", name, err)
		}
		jobs, err := api.BatchV1().Jobs("default").List(ctx, metav1.ListOptions{})
		if err != nil {
			return err
		}
		for _, job := range jobs.Items {
			if strings.HasPrefix(job.Name, name+"-regular-") || job.Name == name+"-job" {
				return fmt.Errorf("release Job %s remains after teardown", job.Name)
			}
		}
	}
	return nil
}
