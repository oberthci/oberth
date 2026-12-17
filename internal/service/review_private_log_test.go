package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestReviewPromotionLogOmitsCredentialMaterial(t *testing.T) {
	for _, side := range []string{"git", "forge"} {
		t.Run(side, func(t *testing.T) {
			f := setup(t)
			f.seed(stepmodel.RunPassed)
			f.source.File = func(context.Context, string, string) (gitport.Ref, gitport.File, error) {
				return gitport.Ref{}, gitport.File{}, &gitport.UnavailableError{Op: side, Command: "fetch", Cause: errors.New("fixture transport refused https://fixture-user:fixture-credential-marker@forge.example/repo; token=fixture-token-marker")}
			}
			_, err := preparePromotion(t, f, caller(), head)
			if err == nil {
				t.Fatal("fixture failure allowed promotion")
			}
			logged := <-f.errors
			for _, marker := range []string{"fixture-user", "fixture-credential-marker", "fixture-token-marker"} {
				if strings.Contains(logged.Error(), marker) {
					t.Error("server promotion log copied synthetic credential material from the native cause")
				}
			}
		})
	}
}
