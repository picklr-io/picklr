package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentity"
	cognitoidtypes "github.com/aws/aws-sdk-go-v2/service/cognitoidentity/types"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// UpdateUserPool, UpdateUserPoolClient and UpdateIdentityPool reset every
// setting the request leaves out, so each updater starts from the live
// resource, carries over what Picklr doesn't manage and sets the rest from
// the configuration.

func (c *PasswordPolicyCfg) policy() *types.UserPoolPolicyType {
	if c == nil {
		return nil
	}
	return &types.UserPoolPolicyType{PasswordPolicy: &types.PasswordPolicyType{
		MinimumLength:                 aws.Int32(int32(c.MinimumLength)),
		RequireUppercase:              c.RequireUppercase,
		RequireLowercase:              c.RequireLowercase,
		RequireNumbers:                c.RequireNumbers,
		RequireSymbols:                c.RequireSymbols,
		TemporaryPasswordValidityDays: int32(c.TemporaryPasswordValidityDays),
	}}
}

func (c *EmailConfigCfg) email() *types.EmailConfigurationType {
	if c == nil {
		return nil
	}
	e := &types.EmailConfigurationType{EmailSendingAccount: types.EmailSendingAccountType(c.EmailSendingAccount)}
	if c.SourceArn != "" {
		e.SourceArn = aws.String(c.SourceArn)
	}
	if c.ReplyToEmailAddress != "" {
		e.ReplyToEmailAddress = aws.String(c.ReplyToEmailAddress)
	}
	return e
}

// updateUserPool changes a user pool's password policy, sign-up, verified
// attributes, MFA and email settings, keeping its users and ID. Tags change
// through the pool's tagger (see withTags).
func (p *Provider) updateUserPool(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired UserPoolConfig
	var state UserPoolState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	out, err := p.cognitoIdpClient.DescribeUserPool(ctx, &cognitoidentityprovider.DescribeUserPoolInput{UserPoolId: &state.UserPoolId})
	if err != nil {
		return nil, fmt.Errorf("failed to describe user pool: %w", err)
	}
	live := out.UserPool
	input := &cognitoidentityprovider.UpdateUserPoolInput{
		UserPoolId:                  &state.UserPoolId,
		Policies:                    live.Policies,
		DeletionProtection:          live.DeletionProtection,
		LambdaConfig:                live.LambdaConfig,
		AutoVerifiedAttributes:      toVerifiedAttrs(desired.AutoVerifiedAttributes),
		SmsVerificationMessage:      live.SmsVerificationMessage,
		EmailVerificationMessage:    live.EmailVerificationMessage,
		EmailVerificationSubject:    live.EmailVerificationSubject,
		VerificationMessageTemplate: live.VerificationMessageTemplate,
		SmsAuthenticationMessage:    live.SmsAuthenticationMessage,
		UserAttributeUpdateSettings: live.UserAttributeUpdateSettings,
		MfaConfiguration:            types.UserPoolMfaType(desired.MfaConfiguration),
		DeviceConfiguration:         live.DeviceConfiguration,
		EmailConfiguration:          live.EmailConfiguration,
		SmsConfiguration:            live.SmsConfiguration,
		UserPoolTags:                live.UserPoolTags,
		AdminCreateUserConfig:       live.AdminCreateUserConfig,
		UserPoolAddOns:              live.UserPoolAddOns,
		AccountRecoverySetting:      live.AccountRecoverySetting,
		PoolName:                    live.Name,
		UserPoolTier:                live.UserPoolTier,
	}
	if policy := desired.PasswordPolicy.policy(); policy != nil {
		if live.Policies != nil {
			policy.SignInPolicy = live.Policies.SignInPolicy
		}
		input.Policies = policy
	}
	if email := desired.EmailConfiguration.email(); email != nil {
		input.EmailConfiguration = email
	}
	admin := types.AdminCreateUserConfigType{}
	if live.AdminCreateUserConfig != nil {
		admin = *live.AdminCreateUserConfig
	}
	admin.AllowAdminCreateUserOnly = !desired.AllowUserSelfSignUp
	input.AdminCreateUserConfig = &admin
	if _, err := p.cognitoIdpClient.UpdateUserPool(ctx, input); err != nil {
		return nil, fmt.Errorf("failed to update user pool: %w", err)
	}
	return unchanged(req)
}

// readUserPoolInputs reads a user pool's live managed settings.
func readUserPoolInputs(p *Provider, ctx context.Context, id string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.cognitoIdpClient.DescribeUserPool(ctx, &cognitoidentityprovider.DescribeUserPoolInput{UserPoolId: &id})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	pool := out.UserPool
	var verified []string
	for _, a := range pool.AutoVerifiedAttributes {
		verified = append(verified, string(a))
	}
	live := map[string]any{
		"allow_user_self_sign_up":  pool.AdminCreateUserConfig == nil || !pool.AdminCreateUserConfig.AllowAdminCreateUserOnly,
		"auto_verified_attributes": liveList(verified, inputs["auto_verified_attributes"]),
	}
	if pool.MfaConfiguration != "" {
		live["mfa_configuration"] = string(pool.MfaConfiguration)
	}
	if inputs["password_policy"] != nil && pool.Policies != nil && pool.Policies.PasswordPolicy != nil {
		pp := pool.Policies.PasswordPolicy
		live["password_policy"] = map[string]any{
			"minimum_length":                   aws.ToInt32(pp.MinimumLength),
			"require_uppercase":                pp.RequireUppercase,
			"require_lowercase":                pp.RequireLowercase,
			"require_numbers":                  pp.RequireNumbers,
			"require_symbols":                  pp.RequireSymbols,
			"temporary_password_validity_days": pp.TemporaryPasswordValidityDays,
		}
	}
	if recorded, ok := inputs["email_configuration"].(map[string]any); ok && !hasReference(recorded["source_arn"]) {
		email := map[string]any{"email_sending_account": "COGNITO_DEFAULT", "source_arn": nil, "reply_to_email_address": nil}
		if e := pool.EmailConfiguration; e != nil {
			if e.EmailSendingAccount != "" {
				email["email_sending_account"] = string(e.EmailSendingAccount)
			}
			if e.SourceArn != nil {
				email["source_arn"] = aws.ToString(e.SourceArn)
			}
			if e.ReplyToEmailAddress != nil {
				email["reply_to_email_address"] = aws.ToString(e.ReplyToEmailAddress)
			}
		}
		live["email_configuration"] = email
	}
	return live, nil
}

// liveList returns live in the recorded order when both hold the same
// items, since AWS doesn't keep the order, and the recorded value when the
// configuration left the list unset and AWS has none.
func liveList(live []string, recorded any) any {
	var rec []string
	list, isList := recorded.([]any)
	for _, v := range list {
		if s, ok := v.(string); ok {
			rec = append(rec, s)
		}
	}
	if len(live) == 0 && (recorded == nil || (isList && len(list) == 0)) {
		return recorded
	}
	a, b := slices.Clone(live), slices.Clone(rec)
	slices.Sort(a)
	slices.Sort(b)
	if slices.Equal(a, b) {
		return recorded
	}
	out := make([]any, len(live))
	for i, s := range live {
		out[i] = s
	}
	return out
}

// updateUserPoolClient changes an app client's name, OAuth settings, URLs,
// auth flows and token validity, keeping its client ID and secret.
func (p *Provider) updateUserPoolClient(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired UserPoolClientConfig
	var state UserPoolClientState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	out, err := p.cognitoIdpClient.DescribeUserPoolClient(ctx, &cognitoidentityprovider.DescribeUserPoolClientInput{
		UserPoolId: &state.UserPoolId, ClientId: &state.ClientId,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to describe user pool client: %w", err)
	}
	live := out.UserPoolClient
	input := &cognitoidentityprovider.UpdateUserPoolClientInput{
		UserPoolId:                               &state.UserPoolId,
		ClientId:                                 &state.ClientId,
		ClientName:                               aws.String(desired.ClientName),
		AllowedOAuthFlowsUserPoolClient:          desired.AllowedOauthFlowsUserPoolClient,
		AllowedOAuthScopes:                       desired.AllowedOauthScopes,
		CallbackURLs:                             desired.CallbackUrls,
		LogoutURLs:                               desired.LogoutUrls,
		SupportedIdentityProviders:               desired.SupportedIdentityProviders,
		AccessTokenValidity:                      desired.AccessTokenValidity,
		IdTokenValidity:                          desired.IdTokenValidity,
		RefreshTokenValidity:                     desired.RefreshTokenValidity,
		TokenValidityUnits:                       live.TokenValidityUnits,
		ReadAttributes:                           live.ReadAttributes,
		WriteAttributes:                          live.WriteAttributes,
		AnalyticsConfiguration:                   live.AnalyticsConfiguration,
		PreventUserExistenceErrors:               live.PreventUserExistenceErrors,
		EnableTokenRevocation:                    live.EnableTokenRevocation,
		EnablePropagateAdditionalUserContextData: live.EnablePropagateAdditionalUserContextData,
		AuthSessionValidity:                      live.AuthSessionValidity,
		DefaultRedirectURI:                       live.DefaultRedirectURI,
	}
	for _, f := range desired.AllowedOauthFlows {
		input.AllowedOAuthFlows = append(input.AllowedOAuthFlows, types.OAuthFlowType(f))
	}
	for _, f := range desired.ExplicitAuthFlows {
		input.ExplicitAuthFlows = append(input.ExplicitAuthFlows, types.ExplicitAuthFlowsType(f))
	}
	if input.DefaultRedirectURI != nil && !slices.Contains(desired.CallbackUrls, *input.DefaultRedirectURI) {
		input.DefaultRedirectURI = nil
	}
	if _, err := p.cognitoIdpClient.UpdateUserPoolClient(ctx, input); err != nil {
		return nil, fmt.Errorf("failed to update user pool client: %w", err)
	}
	return unchanged(req)
}

// readUserPoolClientInputs reads an app client's live managed settings.
func readUserPoolClientInputs(p *Provider, ctx context.Context, _ string, state, inputs map[string]any) (map[string]any, error) {
	poolID, _ := state["userPoolId"].(string)
	clientID, _ := state["clientId"].(string)
	if poolID == "" || clientID == "" {
		return nil, nil
	}
	out, err := p.cognitoIdpClient.DescribeUserPoolClient(ctx, &cognitoidentityprovider.DescribeUserPoolClientInput{
		UserPoolId: &poolID, ClientId: &clientID,
	})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	c := out.UserPoolClient
	var oauthFlows, authFlows []string
	for _, f := range c.AllowedOAuthFlows {
		oauthFlows = append(oauthFlows, string(f))
	}
	for _, f := range c.ExplicitAuthFlows {
		authFlows = append(authFlows, string(f))
	}
	live := map[string]any{
		"client_name":                          aws.ToString(c.ClientName),
		"allowed_oauth_flows_user_pool_client": c.AllowedOAuthFlowsUserPoolClient,
		"allowed_oauth_flows":                  liveList(oauthFlows, inputs["allowed_oauth_flows"]),
		"allowed_oauth_scopes":                 liveList(c.AllowedOAuthScopes, inputs["allowed_oauth_scopes"]),
		"callback_urls":                        liveList(c.CallbackURLs, inputs["callback_urls"]),
		"logout_urls":                          liveList(c.LogoutURLs, inputs["logout_urls"]),
		"supported_identity_providers":         liveList(c.SupportedIdentityProviders, inputs["supported_identity_providers"]),
		"explicit_auth_flows":                  liveList(authFlows, inputs["explicit_auth_flows"]),
		"refresh_token_validity":               c.RefreshTokenValidity,
	}
	if inputs["access_token_validity"] != nil {
		live["access_token_validity"] = aws.ToInt32(c.AccessTokenValidity)
	}
	if inputs["id_token_validity"] != nil {
		live["id_token_validity"] = aws.ToInt32(c.IdTokenValidity)
	}
	return live, nil
}

// updateIdentityPool changes an identity pool's name, unauthenticated access
// and Cognito providers, keeping its ID and identities. Tags change through
// the pool's tagger (see withTags).
func (p *Provider) updateIdentityPool(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired IdentityPoolConfig
	var state IdentityPoolState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	live, err := p.cognitoIdentityClient.DescribeIdentityPool(ctx, &cognitoidentity.DescribeIdentityPoolInput{IdentityPoolId: &state.IdentityPoolId})
	if err != nil {
		return nil, fmt.Errorf("failed to describe identity pool: %w", err)
	}
	input := &cognitoidentity.UpdateIdentityPoolInput{
		IdentityPoolId:                 &state.IdentityPoolId,
		IdentityPoolName:               aws.String(desired.IdentityPoolName),
		AllowUnauthenticatedIdentities: desired.AllowUnauthenticatedIdentities,
		AllowClassicFlow:               live.AllowClassicFlow,
		SupportedLoginProviders:        live.SupportedLoginProviders,
		DeveloperProviderName:          live.DeveloperProviderName,
		OpenIdConnectProviderARNs:      live.OpenIdConnectProviderARNs,
		SamlProviderARNs:               live.SamlProviderARNs,
		IdentityPoolTags:               live.IdentityPoolTags,
	}
	for _, c := range desired.CognitoIdentityProviders {
		input.CognitoIdentityProviders = append(input.CognitoIdentityProviders, cognitoidtypes.CognitoIdentityProvider{
			ClientId:             aws.String(c.ClientId),
			ProviderName:         aws.String(c.ProviderName),
			ServerSideTokenCheck: aws.Bool(c.ServerSideTokenCheck),
		})
	}
	if _, err := p.cognitoIdentityClient.UpdateIdentityPool(ctx, input); err != nil {
		return nil, fmt.Errorf("failed to update identity pool: %w", err)
	}
	state.IdentityPoolName = desired.IdentityPoolName
	stateJSON, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// readIdentityPoolInputs reads an identity pool's live managed settings.
// Providers that reference other resources aren't compared.
func readIdentityPoolInputs(p *Provider, ctx context.Context, id string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.cognitoIdentityClient.DescribeIdentityPool(ctx, &cognitoidentity.DescribeIdentityPoolInput{IdentityPoolId: &id})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	live := map[string]any{
		"identity_pool_name":               aws.ToString(out.IdentityPoolName),
		"allow_unauthenticated_identities": out.AllowUnauthenticatedIdentities,
	}
	if recorded := inputs["cognito_identity_providers"]; recorded != nil && !hasReference(recorded) {
		providers := []any{}
		for _, c := range out.CognitoIdentityProviders {
			providers = append(providers, map[string]any{
				"client_id":               aws.ToString(c.ClientId),
				"provider_name":           aws.ToString(c.ProviderName),
				"server_side_token_check": aws.ToBool(c.ServerSideTokenCheck),
			})
		}
		live["cognito_identity_providers"] = providers
	}
	return live, nil
}
