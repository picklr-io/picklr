package e2e

import (
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
)

// sensitiveAWSConfig has a SecureString parameter, a plain one, a secret
// value and a database whose configuration marks one more property
// sensitive: %[1]s is the emulator endpoint.
const sensitiveAWSConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/SSM.pkl"
import "picklr:/aws/SecretsManager.pkl"
import "picklr:/aws/RDS.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  ssmParameters {
    new SSM.Parameter { name = "secure"; parameterName = "/picklr/sensitive/secure"; parameterType = "SecureString"; value = "secure-value-1" }
    new SSM.Parameter { name = "plain"; parameterName = "/picklr/sensitive/plain"; value = "plain-value-1" }
  }
  secrets {
    new SecretsManager.Secret { name = "picklr-sensitive" }
  }
  secretVersions {
    new SecretsManager.SecretVersion {
      name = "v"
      secretId = "ptr://aws:SecretsManager.Secret/picklr-sensitive/arn"
      secretString = "secret-value-1"
    }
  }
  dbInstances {
    new RDS.Instance {
      name = "db"
      identifier = "picklr-sensitive-db"
      engine = "postgres"
      instanceClass = "db.t3.micro"
      masterUsername = "admin-user-1"
      masterUserPassword = "db-password-1"
      sensitiveProperties { "master_username" }
    }
  }
}
`

// TestSensitiveDefaults_AWS checks that AWS secrets are masked without the
// configuration asking, that a configuration can mask more, and that plain
// values still print.
func TestSensitiveDefaults_AWS(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skip(awsEndpointEnv + " not set")
	}
	resetEmulator(t, endpoint)
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(sensitiveAWSConfig, endpoint))
	secrets := []string{"secure-value-1", "secret-value-1", "db-password-1", "admin-user-1"}

	out := mustRun(t, dir, "plan")
	for _, s := range secrets {
		assert.NotContains(t, out, s)
	}
	assert.Contains(t, out, "plain-value-1", "plain values still print")

	mustRun(t, dir, "apply", "--auto-approve")
	defer mustRun(t, dir, "destroy", "--auto-approve")
	for _, addr := range []string{"aws:SSM.Parameter.secure", "aws:SecretsManager.SecretVersion.v", "aws:RDS.Instance.db"} {
		out := mustRun(t, dir, "state", "show", addr)
		for _, s := range secrets {
			assert.NotContains(t, out, s, addr)
		}
		assert.Contains(t, out, "(sensitive value)", addr)
	}
	out = mustRun(t, dir, "show", "--json")
	for _, s := range secrets {
		assert.NotContains(t, out, s)
	}
}
