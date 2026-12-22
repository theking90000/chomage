package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/theking90000/chomage/configuration/resources"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
)

func (cmd command) simulate(ctx context.Context, desired instance.Config) int {
	cmd.step("Comparing offline observations")
	state, err := offline(cmd.fixture)
	if err != nil {
		return cmd.stopped(err)
	}
	p := reconcile.Compare(desired, state)
	checkInterruption(ctx, &p)
	if desired.GitOps != nil && p.Converged() {
		p.Block("gitops", "offline", "offline evidence cannot verify a remote delivery")
	}
	return cmd.report(summarize(desired, state, p, "offline simulation"))
}

func offline(path string) (reconcile.State, error) {
	var s reconcile.State
	f, err := os.Open(path)
	if err != nil {
		return s, errors.New("cannot read offline observation")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > resources.MaxDocument {
		return s, errors.New("offline observation is too large or is not a regular file")
	}
	d := json.NewDecoder(io.LimitReader(f, resources.MaxDocument+1))
	d.DisallowUnknownFields()
	if d.Decode(&s) != nil || d.Decode(new(any)) != io.EOF || s.Machines == nil {
		return reconcile.State{}, errors.New("invalid observation JSON")
	}
	return s, nil
}
