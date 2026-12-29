package main

import "fmt"

func addOperator(w *wizard) error { return w.operator(false) }

func doctorOperator(w *wizard) error {
	out := w.out
	cluster, err := w.cluster()
	if err != nil {
		return err
	}
	_, remote, _ := localRemote()
	branch := currentBranch()
	pkg, err := w.Get(id("packages", "Package", "chomage-operator"))
	if err != nil {
		fmt.Fprintln(out, "Run chomage add operator to configure the operator.")
		return nil
	}
	sync, err := w.Get(id("git", "GitSync", cluster+"-sync"))
	if err != nil {
		fmt.Fprintln(out, "Run chomage git sync to configure GitSync.")
		return nil
	}
	fields := sync.Spec()
	if fields["url"] != remote || fields["branch"] != branch {
		fmt.Fprintln(out, "! GitSync differs from local branch or remote")
	}
	fmt.Fprintln(out, "Operator and GitSync declared. Cluster installation not checked.")
	if w.personal == nil {
		if w.tty == nil || !w.yes("Unlock credentials to verify the deploy key and SSH host entry?", false) {
			return nil
		}
		if err = w.unlock(); err != nil {
			return err
		}
	}
	if err = w.loadSync(cluster, pkg.Spec()); err != nil {
		return err
	}
	p := w.syncPlan
	fmt.Fprintln(out, "✓ Deploy credential readable and SSH host entry present")
	if repo := githubRepo(p.url); repo != "" {
		return w.register(repo, p)
	}
	return nil
}
