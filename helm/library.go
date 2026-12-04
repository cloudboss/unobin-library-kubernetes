package helm

import (
	"github.com/cloudboss/unobin/pkg/runtime"

	config "github.com/cloudboss/unobin-library-kubernetes/config/helm"
)

func Library() *runtime.Library {
	return &runtime.Library{
		Name:        "helm",
		Description: "Helm for Unobin.",
		Compatibility: runtime.LibraryCompatibility{
			RequiredAPI: "1.2", SuggestedUnobinVersion: "v0.14.0",
		},
		Configuration: config.LibraryConfiguration(),
	}
}
