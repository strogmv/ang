package sharedsteps

import (
	"github.com/strogmv/ang/angir/ir"
	"github.com/strogmv/ang/compiler"
	"github.com/strogmv/ang/compiler/emitter"
	"github.com/strogmv/ang/compiler/emitter/contracts"
	"github.com/strogmv/ang/compiler/generator"
)

type RegisterInput struct {
	Em         *emitter.Emitter
	IRSchema   *ir.Schema
	ProjectDef *contracts.ProjectDef
	AuthDef    *contracts.AuthDef
}

func Register(registry *generator.StepRegistry, in RegisterInput) {
	if in.IRSchema == nil {
		in.IRSchema = &ir.Schema{}
	}

	registry.Register(generator.Step{
		Name:     "OpenAPI",
		Requires: []compiler.Capability{compiler.CapabilityHTTP},
		Run: func() error {
			return in.Em.EmitOpenAPIFromIR(in.IRSchema, in.ProjectDef, in.AuthDef)
		},
	})
	registry.Register(generator.Step{
		Name:     "AsyncAPI",
		Requires: []compiler.Capability{compiler.CapabilityEvents},
		Run: func() error {
			return in.Em.EmitAsyncAPIFromIR(in.IRSchema, in.ProjectDef)
		},
	})
	registry.Register(generator.Step{
		Name: "System Manifest",
		Run: func() error {
			return in.Em.EmitManifest(in.IRSchema)
		},
	})
}
