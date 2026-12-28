package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/reponame"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func portableIssueSnapshot(ctx context.Context, remote *client.Client, write func(model.IssueImportRecord) error) error {
	dir, err := os.MkdirTemp("", "oberth-portable-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	return readIssueSnapshot(ctx, remote, dir, &store.IssueExport{Write: write})
}

func (a *portableArchive) captureIssues(ctx context.Context, remote *client.Client) error {
	// Reuse the ordinary JSONL splitter without ever publishing plaintext files.
	files := issueFiles{writePart: func(part string) error {
		a.size += len(part)
		if a.size > installer.PortableBytes {
			return portableSize()
		}
		a.parts = append(a.parts, part)
		return nil
	}}
	if err := portableIssueSnapshot(ctx, remote, files.add); err != nil {
		return err
	}
	if err := files.flush(); err != nil {
		return err
	}
	a.header.Parts, a.header.Issues = len(a.parts), files.summary.Count
	return nil
}

func (a *portableArchive) checkIssues() error {
	seen := map[int64]bool{}
	milestones := map[int64]model.Issue{}
	for _, part := range a.parts {
		batch, err := decodeExportFile(part)
		if err != nil {
			return portableInvalid()
		}
		envelope, err := json.Marshal(apicontract.IssueImportArgs{JSONL: part, DryRun: true})
		if err != nil || len(envelope) > apicontract.RequestBytes {
			return portableInvalid()
		}
		if err := checkPortableRecords(batch.Records, seen, milestones); err != nil {
			return err
		}
	}
	if len(seen) != a.header.Issues {
		return portableInvalid()
	}
	return nil
}

func (a *portableArchive) apply(ctx context.Context, remote *client.Client) error {
	if err := a.checkSecretTarget(ctx, remote); err != nil {
		return err
	}
	if err := a.checkIssueTarget(ctx, remote); err != nil {
		return err
	}
	if err := a.importIssueParts(ctx, remote); err != nil {
		return err
	}
	for _, secret := range a.secrets {
		write := apicontract.WithRestoreScope(ctx, secret.Scope)
		if _, err := remote.PutSecret(write, secret.Target, secret.Value); err != nil {
			return installationProblem("Portable restore stopped.", "Check imported issues and all target accounts before retrying as some writes may have completed.")
		}
	}
	return nil
}

func (a *portableArchive) importIssueParts(ctx context.Context, remote *client.Client) error {
	for i, part := range a.parts {
		if err := importPortableIssues(ctx, remote, part, false); err != nil {
			if i == 0 {
				return err
			}
			problem := publicerr.Classify(err)
			problem.Context = slices.DeleteFunc(problem.Context, func(line string) bool { return line == stateport.NoIssuesImported })
			problem.Context = append(problem.Context, fmt.Sprintf("Stopped at issue part %d of %d. Earlier parts were imported or already present.", i+1, len(a.parts)))
			return problem
		}
	}
	return nil
}

func importPortableIssues(ctx context.Context, remote *client.Client, part string, dry bool) error {
	var result stateport.IssueImportResult
	q := apicontract.IssueImportArgs{JSONL: part, DryRun: dry}
	if err := remote.Invoke(ctx, "issue_import", q, &result); err != nil {
		return issueImportFailure(err)
	}
	batch, err := decodeExportFile(part)
	if err != nil || result.Count != len(batch.Records) || result.SHA256 != batch.FileSHA256 || result.DryRun != dry {
		return installationProblem("Issue import receipt is incomplete.", "Inspect the target and replay the same archive to confirm the imported records.")
	}
	return nil
}

// A later part can depend on a milestone in an earlier, uncommitted part.
// Validate the whole graph offline. Check every occupied part with the real
// importer so only exact replays proceed, including after an interruption.
func (a *portableArchive) checkIssueTarget(ctx context.Context, remote *client.Client) error {
	switch len(a.parts) {
	case 0:
		return nil
	case 1:
		return importPortableIssues(ctx, remote, a.parts[0], true)
	}
	var page apicontract.UpstreamPage
	if err := remote.Invoke(ctx, "upstream_list", apicontract.UpstreamListArgs{}, &page); err != nil {
		return err
	}
	upstreams := map[string]bool{}
	for _, u := range page.Upstreams {
		upstreams[u.Name] = true
	}
	// A replay keeps local edits. Retain only IDs and the current milestone graph.
	existing := map[int64]*model.Issue{}
	if err := portableIssueSnapshot(ctx, remote, func(v model.IssueImportRecord) error {
		existing[v.ID] = nil
		if v.Kind == model.IssueMilestone {
			existing[v.ID] = &model.Issue{ID: v.ID, Kind: v.Kind, Upstream: v.Upstream, Milestones: v.Milestones}
		}
		return nil
	}); err != nil {
		return err
	}
	return a.checkExistingParts(ctx, remote, upstreams, existing)
}

func (a *portableArchive) checkExistingParts(ctx context.Context, remote *client.Client, upstreams map[string]bool, existing map[int64]*model.Issue) error {
	for _, part := range a.parts {
		batch, err := decodeExportFile(part)
		if err != nil {
			return err
		}
		occupied := false
		for i, v := range batch.Records {
			if !v.Global && !upstreams[v.Upstream] {
				return installationProblem("An issue upstream is missing.", "Register all source upstream names on the destination before restoring issues.")
			}
			if _, ok := existing[v.ID]; ok {
				occupied = true
				continue
			}
			if err := checkRestoredParents(v, existing); err != nil {
				return stateport.ImportContext(err, batch.Line(i), v.ID)
			}
		}
		if occupied {
			if err := importPortableIssues(ctx, remote, part, true); err != nil {
				return err
			}
		}
	}
	return nil
}

// Parents absent from the destination were checked in archive order.
func checkRestoredParents(v model.IssueImportRecord, existing map[int64]*model.Issue) error {
	issue := model.Issue{ID: v.ID, Kind: v.Kind, Upstream: v.Upstream}
	for _, id := range v.Milestones {
		if parent := existing[id]; parent != nil {
			if err := issue.ValidateMilestoneLink(*parent, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkPortableRecords(records []model.IssueImportRecord, seen map[int64]bool, milestones map[int64]model.Issue) error {
	for _, v := range records {
		if seen[v.ID] || !v.Global && reponame.ValidateUpstreamName(v.Upstream) != nil {
			return portableInvalid()
		}
		seen[v.ID] = true
		issue := v.Issue(model.IssueImportSource{})
		for _, parent := range v.Milestones {
			if issue.ValidateMilestoneLink(milestones[parent], false) != nil {
				return portableInvalid()
			}
		}
		if v.Kind == model.IssueMilestone {
			milestones[v.ID] = issue
		}
	}
	return nil
}
