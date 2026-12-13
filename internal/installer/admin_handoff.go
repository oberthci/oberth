package installer

import "context"

// Retire local files only after the replacement server accepts the profile.
func (e *Engine) readyProfile(ctx context.Context, profile Profile, id string) (Profile, error) {
	profile, err := e.activateProfile(profile, id)
	if err != nil {
		return Profile{}, err
	}
	helper, repointed := e.repointGit(ctx, profile)
	if repointed {
		if err := e.Credentials.prune(profile, helper); err != nil {
			return Profile{}, err
		}
	}
	return profile, nil
}

func (e *Engine) activateProfile(profile Profile, id string) (Profile, error) {
	if profile.BootstrapPending {
		profile = profile.activatedAdministrator()
		if err := e.Credentials.saveProfile(profile, id); err != nil {
			return Profile{}, err
		}
	}
	return profile, nil
}

func (e *Engine) completeProfile(profile Profile, id string) (Profile, error) {
	if !profile.Ready {
		profile.Ready = true
		if err := e.Credentials.saveProfile(profile, id); err != nil {
			return Profile{}, err
		}
	}
	return profile, nil
}

func (p Profile) activatedAdministrator() Profile {
	p.BootstrapPending = false
	p.PreviousAdminKey = ""
	return p
}

func (e *Engine) completeAdministrator(ctx context.Context, profile Profile, a admin) (Profile, error) {
	return profile, e.bootstrap(ctx, profile.Namespace, a, profile.PreviousAdminKey)
}

func (e *Engine) administratorRollout(r Record) bool {
	profile, err := e.Credentials.profile()
	return err != nil || profile.AdminKey != r.AdminKey
}
