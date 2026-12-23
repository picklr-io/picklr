package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/codepipeline"
	cpTypes "github.com/aws/aws-sdk-go-v2/service/codepipeline/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// declaration builds the pipeline structure CreatePipeline and
// UpdatePipeline take.
func (c PipelineConfig) declaration() *cpTypes.PipelineDeclaration {
	var stages []cpTypes.StageDeclaration
	for _, s := range c.Stages {
		var actions []cpTypes.ActionDeclaration
		for _, a := range s.Actions {
			var outputs []cpTypes.OutputArtifact
			for _, o := range a.OutputArtifacts {
				outputs = append(outputs, cpTypes.OutputArtifact{Name: aws.String(o.Name)})
			}
			var inputs []cpTypes.InputArtifact
			for _, i := range a.InputArtifacts {
				inputs = append(inputs, cpTypes.InputArtifact{Name: aws.String(i.Name)})
			}
			actions = append(actions, cpTypes.ActionDeclaration{
				Name: aws.String(a.Name),
				ActionTypeId: &cpTypes.ActionTypeId{
					Category: cpTypes.ActionCategory(a.ActionTypeId.Category),
					Owner:    cpTypes.ActionOwner(a.ActionTypeId.Owner),
					Provider: aws.String(a.ActionTypeId.Provider),
					Version:  aws.String(a.ActionTypeId.Version),
				},
				RunOrder:        aws.Int32(int32(a.RunOrder)),
				Configuration:   a.Configuration,
				OutputArtifacts: outputs,
				InputArtifacts:  inputs,
			})
		}
		stages = append(stages, cpTypes.StageDeclaration{Name: aws.String(s.Name), Actions: actions})
	}
	return &cpTypes.PipelineDeclaration{
		Name:    aws.String(c.Name),
		RoleArn: aws.String(c.RoleArn),
		ArtifactStore: &cpTypes.ArtifactStore{
			Type:     cpTypes.ArtifactStoreType(c.ArtifactStore.Type),
			Location: aws.String(c.ArtifactStore.Location),
		},
		Stages: stages,
	}
}

// updatePipeline replaces a pipeline's role, artifact store and stages with
// UpdatePipeline, keeping the pipeline and its execution history. The name
// forces a new pipeline.
func (p *Provider) updatePipeline(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired PipelineConfig
	var state PipelineState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	decl := desired.declaration()
	decl.Name = aws.String(state.Name)
	live, err := p.codepipelineClient.GetPipeline(ctx, &codepipeline.GetPipelineInput{Name: &state.Name})
	if err != nil {
		return nil, fmt.Errorf("failed to read pipeline: %w", err)
	}
	if live.Pipeline != nil {
		decl.Version = live.Pipeline.Version
	}
	if _, err := p.codepipelineClient.UpdatePipeline(ctx, &codepipeline.UpdatePipelineInput{Pipeline: decl}); err != nil {
		return nil, fmt.Errorf("failed to update pipeline: %w", err)
	}
	return unchanged(req)
}

// livePipelineStages turns a pipeline's live stages into the shape its
// recorded inputs have: an action's empty configuration and artifact lists
// are null, as an unset Pkl field is.
func livePipelineStages(stages []cpTypes.StageDeclaration) ([]any, error) {
	type action struct {
		Name            string            `json:"name"`
		ActionTypeID    ActionTypeId      `json:"action_type_id"`
		RunOrder        int32             `json:"run_order"`
		Configuration   map[string]string `json:"configuration"`
		OutputArtifacts []Artifact        `json:"output_artifacts"`
		InputArtifacts  []Artifact        `json:"input_artifacts"`
	}
	type stage struct {
		Name    string   `json:"name"`
		Actions []action `json:"actions"`
	}
	out := []stage{}
	for _, s := range stages {
		st := stage{Name: aws.ToString(s.Name), Actions: []action{}}
		for _, a := range s.Actions {
			ac := action{Name: aws.ToString(a.Name), RunOrder: aws.ToInt32(a.RunOrder)}
			if ac.RunOrder == 0 {
				ac.RunOrder = 1
			}
			if t := a.ActionTypeId; t != nil {
				ac.ActionTypeID = ActionTypeId{Category: string(t.Category), Owner: string(t.Owner),
					Provider: aws.ToString(t.Provider), Version: aws.ToString(t.Version)}
			}
			if len(a.Configuration) > 0 {
				ac.Configuration = a.Configuration
			}
			for _, o := range a.OutputArtifacts {
				ac.OutputArtifacts = append(ac.OutputArtifacts, Artifact{Name: aws.ToString(o.Name)})
			}
			for _, i := range a.InputArtifacts {
				ac.InputArtifacts = append(ac.InputArtifacts, Artifact{Name: aws.ToString(i.Name)})
			}
			st.Actions = append(st.Actions, ac)
		}
		out = append(out, st)
	}
	var list []any
	if err := remarshal(out, &list); err != nil {
		return nil, err
	}
	return list, nil
}

// readPipelineInputs reads a pipeline's role, artifact store and stages.
// Attributes whose recorded inputs hold a reference keep their recorded
// value.
func readPipelineInputs(p *Provider, ctx context.Context, name string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.codepipelineClient.GetPipeline(ctx, &codepipeline.GetPipelineInput{Name: &name})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if out.Pipeline == nil {
		return nil, nil
	}
	pl := out.Pipeline
	live := map[string]any{}
	if !hasReference(inputs["role_arn"]) {
		live["role_arn"] = aws.ToString(pl.RoleArn)
	}
	if pl.ArtifactStore != nil && !hasReference(inputs["artifact_store"]) {
		live["artifact_store"] = map[string]any{
			"type":     string(pl.ArtifactStore.Type),
			"location": aws.ToString(pl.ArtifactStore.Location),
		}
	}
	if !hasReference(inputs["stages"]) {
		stages, err := livePipelineStages(pl.Stages)
		if err != nil {
			return nil, err
		}
		live["stages"] = stages
	}
	return live, nil
}
