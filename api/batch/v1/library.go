package v1

import (
	"github.com/cloudboss/unobin/pkg/runtime"

	"github.com/cloudboss/unobin-library-kubernetes/config/kubernetes"
	svc "github.com/cloudboss/unobin-library-kubernetes/internal/api/batch/v1"
)

func Library() *runtime.Library {
	base := runtime.MakeResource[
		svc.JobResource, *svc.JobResourceOutput, *kubernetes.Configuration,
	]((&svc.JobResource{}).ResourceDefinition())
	cron := runtime.MakeResource[
		svc.CronJobResource, *svc.CronJobResourceOutput, *kubernetes.Configuration,
	]((&svc.CronJobResource{}).ResourceDefinition())
	return &runtime.Library{
		Name:        "kubernetes-batch-v1",
		Description: "Kubernetes batch/v1 objects for Unobin.",
		Compatibility: runtime.LibraryCompatibility{
			RequiredAPI:            "1.2",
			SuggestedUnobinVersion: "v0.15.0-a.11",
		},
		Configuration: kubernetes.LibraryConfiguration(),
		DataSources: map[string]runtime.DataSourceRegistration{
			"cron-job": runtime.MakeDataSource[
				svc.CronJobDataSource, *svc.CronJobDataSourceOutput, *kubernetes.Configuration,
			](),
			"job": runtime.MakeDataSource[
				svc.JobDataSource, *svc.JobDataSourceOutput, *kubernetes.Configuration,
			](),
		},
		Actions: map[string]runtime.ActionRegistration{
			"run-cron-job": runtime.MakeAction[
				svc.RunCronJobAction, *svc.RunCronJobActionOutput, *kubernetes.Configuration,
			](),
		},
		Resources: map[string]runtime.ResourceRegistration{
			"cron-job": svc.MakeCronJobRegistration[
				svc.CronJobResource, *svc.CronJobResourceOutput,
			](cron, cron.Read, cron.KnownReplacementReasons),
			"job": svc.MakeJobRegistration[svc.JobResource, *svc.JobResourceOutput](
				base, base.Read, base.KnownReplacementReasons),
		},
	}
}
