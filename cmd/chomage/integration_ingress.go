package main

import (
	"errors"
	"fmt"

	"github.com/theking90000/chomage/packages/git/editor"
)

func addIngress(w *wizard) error {
	key := id("packages", "Package", "ingress")
	if _, err := w.Get(key); err == nil {
		return errors.New("Package/ingress already exists. Declare an HTTPRoute referencing an Edge Gateway")
	} else if !errors.Is(err, editor.ErrNotFound) {
		return err
	}
	w.stem = "ingress"
	fields, err := w.chart("ingress")
	if err != nil {
		return err
	}
	fmt.Fprintln(w.out, "Declare an HTTPRoute referencing your Edge by name in namespace chomage-ingress. Only trusted operators should have route write access.")
	return w.add(key, fields)
}

func doctorIngress(w *wizard) error {
	pkg, err := w.Get(id("packages", "Package", "ingress"))
	if errors.Is(err, editor.ErrNotFound) {
		return nil
	}
	if err == nil && pkg.Spec()["chart"] != "ingress" {
		return errors.New("unexpected Package/ingress chart")
	}
	return err
}
