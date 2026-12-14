package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/cloudboss/unobin/pkg/encrypters"
	"github.com/cloudboss/unobin/pkg/runtime"
	"github.com/cloudboss/unobin/pkg/sdk/encrypt"
	"github.com/cloudboss/unobin/pkg/state/local"
	corev1 "k8s.io/api/core/v1"
	apiextensions "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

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
	if build == "" {
		return fmt.Errorf("VERIFY_BUILD_DIR is required")
	}
	if stage != "applied" && stage != "updated" && stage != "destroyed" {
		return fmt.Errorf("invalid VERIFY_PHASE %q", stage)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := verifyAbsent(ctx); err != nil {
		return err
	}
	if stage == "destroyed" {
		return nil
	}
	planName, message := "plan.ubp", "initial"
	if stage == "updated" {
		planName, message = "plan-update.ubp", "updated"
	}
	body, err := os.ReadFile(filepath.Join(build, planName))
	if err != nil {
		return err
	}
	plan, err := runtime.OpenPlan(ctx, body,
		func(context.Context, *runtime.StateRef) (encrypt.Encrypter, error) {
			return encrypters.Noop{}, nil
		})
	if err != nil {
		return err
	}
	store, err := local.NewStore(filepath.Join(build, ".unobin/state"),
		plan.Factory.Name, plan.Stack, encrypters.Noop{})
	if err != nil {
		return err
	}
	snapshot, err := store.Current(ctx)
	if err != nil {
		return err
	}
	var outputs struct {
		Local   helm.TemplateDataSourceOutput
		Checked helm.TemplateDataSourceOutput
	}
	if err := runtime.Decode(&outputs, snapshot.Outputs); err != nil {
		return err
	}
	want, err := expected(message)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(want, outputs.Local) || !reflect.DeepEqual(want, outputs.Checked) {
		return fmt.Errorf("compiled template results differ from the complete expected render")
	}
	if err := verifyOwnership(ctx); err != nil {
		return err
	}
	if err := verifySources(ctx, build); err != nil {
		return err
	}
	return verifyAbsent(ctx)
}

func verifyOwnership(ctx context.Context) (result error) {
	api, err := client.New(nil)
	if err != nil {
		return err
	}
	maps := api.CoreV1().ConfigMaps("default")
	created, err := maps.Create(ctx, &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name: "unobin-template-main", Namespace: "default",
			Labels:      map[string]string{"unobin-template-fixture": "ownership"},
			Annotations: map[string]string{"example.test/fixture": "unchanged"},
		},
		Data: map[string]string{"message": "fixture"},
	}, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("create ownership fixture: %w", err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		err := maps.Delete(cleanup, created.Name, metav1.DeleteOptions{
			Preconditions: &metav1.Preconditions{UID: &created.UID},
		})
		if err != nil {
			result = errors.Join(result, fmt.Errorf("delete ownership fixture: %w", err))
		}
	}()
	before, err := maps.Get(ctx, created.Name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	request := helm.TemplateDataSource{
		Chart: "testdata/charts/render", Name: "unobin-template", Validate: new(true),
		Set: new([]helm.SetValue{{Name: "message", Value: new("ownership-check")}}),
	}
	configuration := &config.Configuration{Namespace: new("default")}
	for _, disabled := range []*bool{nil, new(true)} {
		request.DisableOpenapiValidation = disabled
		out, err := request.Read(ctx, configuration)
		if err == nil || out != nil {
			return fmt.Errorf("template accepted an unowned ConfigMap or returned partial output")
		}
		cause := errors.Unwrap(err)
		if cause == nil || !strings.Contains(cause.Error(), "invalid ownership metadata") {
			return fmt.Errorf("template failed without the expected ownership conflict")
		}
		after, err := maps.Get(ctx, created.Name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(before, after) {
			return fmt.Errorf("template changed the ownership fixture")
		}
	}
	return nil
}

func expected(message string) (helm.TemplateDataSourceOutput, error) {
	main := "---\n# Source: render/templates/main.yaml\napiVersion: v1\nkind: ConfigMap\n" +
		"metadata:\n  name: unobin-template-main\n  namespace: default\ndata:\n" +
		"  message: \"" + message + "\"\n"
	hook := "---\n# Source: render/templates/hook.yaml\napiVersion: v1\nkind: ConfigMap\n" +
		"metadata:\n  name: unobin-template-hook\n  annotations:\n    helm.sh/hook: pre-install\n"
	crd, err := os.ReadFile("testdata/charts/render/crds/widgets.yaml")
	if err != nil {
		return helm.TemplateDataSourceOutput{}, err
	}
	return helm.TemplateDataSourceOutput{
		Manifest:  main + hook,
		Manifests: map[string]string{"templates/main.yaml": main, "templates/hook.yaml": hook},
		Crds:      []string{string(crd)}, Notes: "Render unobin-template without installation.\n",
	}, nil
}

func verifyAbsent(ctx context.Context) error {
	api, err := client.New(nil)
	if err != nil {
		return err
	}
	for _, name := range []string{
		"unobin-template-main", "unobin-template-hook", "unobin-template-child",
	} {
		_, err := api.CoreV1().ConfigMaps("default").Get(ctx, name, metav1.GetOptions{})
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("template object %s exists or lookup failed: %v", name, err)
		}
	}
	filter := metav1.ListOptions{LabelSelector: "owner=helm,name=unobin-template"}
	secrets, err := api.CoreV1().Secrets("default").List(ctx, filter)
	if err != nil {
		return err
	}
	maps, err := api.CoreV1().ConfigMaps("default").List(ctx, filter)
	if err != nil {
		return err
	}
	if len(secrets.Items) != 0 || len(maps.Items) != 0 {
		return fmt.Errorf("template wrote Helm release history")
	}
	configuration, err := client.Load(nil)
	if err != nil {
		return err
	}
	extensions, err := apiextensions.NewForConfig(configuration)
	if err != nil {
		return err
	}
	_, err = extensions.ApiextensionsV1().CustomResourceDefinitions().Get(ctx,
		"unobintemplatewidgets.example.test", metav1.GetOptions{})
	if !apierrors.IsNotFound(err) {
		return fmt.Errorf("template CRD exists or lookup failed: %v", err)
	}
	return nil
}
