package helm

import (
	"bytes"
	"errors"
	"os/exec"

	"helm.sh/helm/v3/pkg/postrender"
)

type Postrender struct {
	BinaryPath string
	Args       *[]string
}

type protectedPostRenderer struct {
	renderer postrender.PostRenderer
}

func PreparePostRenderer(binaryPath string, args []string) (postrender.PostRenderer, error) {
	renderer, err := postrender.NewExec(binaryPath, args...)
	if err != nil {
		return nil, redactError("prepare Helm postrenderer", err)
	}
	return &protectedPostRenderer{renderer: renderer}, nil
}

func (p *protectedPostRenderer) Run(input *bytes.Buffer) (*bytes.Buffer, error) {
	output, err := p.renderer.Run(input)
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return nil, &operationError{
				message: "execute Helm postrenderer: " + exitErr.Error(), cause: err,
			}
		}
		return nil, &operationError{message: "execute Helm postrenderer failed", cause: err}
	}
	return output, nil
}
