package installer

import "context"

// Retire local files only after the replacement server accepts the profile.
func (e *Engine) readyProfile(ctx context.Context, profile Profile, id string) (Profile, error) {
	helper, repointed := e.repointGit(ctx, profile)
	if repointed {
		if err := e.Credentials.prune(profile, helper); err != nil {
			return Profile{}, err
		}
	}
	if !profile.Ready {
		profile.Ready = true
		if err := e.Credentials.saveProfile(profile, id); err != nil {
			return Profile{}, err
		}
	}
	return profile, nil
}

func (e *Engine) completeAdministrator(ctx context.Context, profile Profile, a admin) (Profile, error) {
	if err := e.bootstrap(ctx, profile.Namespace, a, profile.PreviousAdminKey); err != nil {
		return Profile{}, err
	}
	profile.BootstrapPending = false
	profile.PreviousAdminKey = ""
	return profile, e.Credentials.saveProfile(profile, a.id)
}

func (e *Engine) administratorRollout(r Record) bool {
	profile, err := e.Credentials.profile()
	return err != nil || profile.AdminKey != r.AdminKey
}
