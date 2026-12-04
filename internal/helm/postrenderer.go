package helm

import (
	"bytes"

	"helm.sh/helm/v3/pkg/postrender"
)

type operationError struct {
	operation string
	cause     error
}

func (e *operationError) Error() string { return e.operation + " failed" }
func (e *operationError) Unwrap() error { return e.cause }

func protectedError(operation string, cause error) error {
	return &operationError{operation: operation, cause: cause}
}

type protectedPostRenderer struct {
	renderer postrender.PostRenderer
}

func PreparePostRenderer(binaryPath string, args []string) (postrender.PostRenderer, error) {
	renderer, err := postrender.NewExec(binaryPath, args...)
	if err != nil {
		return nil, protectedError("prepare Helm postrenderer", err)
	}
	return &protectedPostRenderer{renderer: renderer}, nil
}

func (p *protectedPostRenderer) Run(input *bytes.Buffer) (*bytes.Buffer, error) {
	output, err := p.renderer.Run(input)
	if err != nil {
		return nil, protectedError("execute Helm postrenderer", err)
	}
	return output, nil
}
