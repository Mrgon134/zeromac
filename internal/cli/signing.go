package cli

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Mrgon134/zeromac/internal/asc"
	"github.com/Mrgon134/zeromac/internal/config"
	"github.com/Mrgon134/zeromac/internal/entitlements"
	"github.com/Mrgon134/zeromac/internal/gh"
	"github.com/Mrgon134/zeromac/internal/signing"
)

func (a *app) cmdSigningSetup(args []string) error {
	fs := newFlagSet("signing setup")
	keyID := fs.String("key-id", "", "")
	issuerID := fs.String("issuer-id", "", "")
	keyPath := fs.String("key-path", "", "")
	repoFlag := fs.String("repo", "", "")
	p12pw := fs.String("p12-password", "", "")
	dryRun := fs.Bool("dry-run", false, "")
	skipUpload := fs.Bool("skip-upload", false, "")
	outDir := fs.String("out-dir", filepath.Join(".zeromac", "signing"), "")
	if err := fs.Parse(args); err != nil {
		return flagErr(fs, err)
	}
	if fs.NArg() > 0 {
		return usagef("signing setup: unexpected argument %q", fs.Arg(0))
	}

	cfg, err := config.Load(a.g.Dir)
	if err != nil {
		return err
	}
	creds, err := a.loadASC(*keyID, *issuerID, *keyPath)
	if err != nil {
		return err
	}
	var missing []string
	if creds.KeyID == "" {
		missing = append(missing, "--key-id / ASC_KEY_ID")
	}
	if creds.IssuerID == "" {
		missing = append(missing, "--issuer-id / ASC_ISSUER_ID")
	}
	if len(creds.KeyPEM) == 0 {
		missing = append(missing, "--key-path / ASC_KEY_P8_PATH")
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing App Store Connect credentials: %s", strings.Join(missing, ", "))
	}
	ecKey, err := asc.ParseP8(creds.KeyPEM)
	if err != nil {
		return err
	}

	out := *outDir
	if !filepath.IsAbs(out) {
		out = filepath.Join(a.g.Dir, out)
	}
	if err := os.MkdirAll(out, 0o700); err != nil {
		return err
	}
	// MkdirAll leaves an existing directory's mode alone; tighten it.
	_ = os.Chmod(out, 0o700)
	if filepath.Base(filepath.Dir(out)) == ".zeromac" {
		_ = os.Chmod(filepath.Dir(out), 0o700)
	}

	// 1. RSA key + CSR, natively.
	rsaKey, err := signing.GenerateRSAKey()
	if err != nil {
		return err
	}
	csrPEM, err := signing.CreateCSR(rsaKey, "zeromac "+cfg.AppName, "")
	if err != nil {
		return err
	}
	if _, err := signing.ParseCSR(csrPEM); err != nil {
		return fmt.Errorf("generated CSR failed verification: %w", err)
	}
	keyFile := filepath.Join(out, "distribution.key.pem")
	csrFile := filepath.Join(out, "distribution.csr")
	if err := writePrivate(keyFile, signing.EncodeRSAPrivateKeyPEM(rsaKey)); err != nil {
		return err
	}
	if err := os.WriteFile(csrFile, csrPEM, 0o644); err != nil {
		return err
	}

	// 2. Verify we can sign an App Store Connect JWT with the .p8 key.
	now := time.Now()
	token, err := asc.SignJWT(ecKey, creds.KeyID, creds.IssuerID, now, asc.TokenLifetime)
	if err != nil {
		return err
	}
	if _, err := asc.VerifyJWT(&ecKey.PublicKey, token, now); err != nil {
		return fmt.Errorf("JWT self-verification failed: %w", err)
	}

	if *dryRun {
		res := map[string]any{
			"ok": true, "command": "signing setup", "dry_run": true,
			"app_name": cfg.AppName, "bundle_id": cfg.BundleID,
			"key_id": creds.KeyID, "issuer_id": creds.IssuerID,
			"jwt_signed": true, "jwt_verified": true, "jwt_algorithm": "ES256",
			"rsa_key_bits":     rsaKey.N.BitLen(),
			"private_key_path": keyFile, "csr_path": csrFile,
			"note": "dry run: no App Store Connect or GitHub changes were made",
		}
		if cfg.Capabilities.Enabled() {
			plist, _ := entitlements.Generate(cfg.Capabilities)
			res["capabilities"] = cfg.Capabilities.Types()
			res["entitlements_path"] = entitlements.RelPath(cfg.AppName)
			res["entitlements_written"] = false
			res["entitlements_preview"] = string(plist)
		}
		if a.g.JSON {
			a.emit(res)
			return nil
		}
		fmt.Fprintf(a.stdout, "Dry run OK for %s (%s)\n", cfg.AppName, cfg.BundleID)
		fmt.Fprintf(a.stdout, "  + RSA-%d private key: %s\n  + CSR (signature verified): %s\n", rsaKey.N.BitLen(), keyFile, csrFile)
		fmt.Fprintf(a.stdout, "  + ES256 JWT signed with key %s and verified\n", creds.KeyID)
		if cfg.Capabilities.Enabled() {
			fmt.Fprintf(a.stdout, "  + would enable capabilities: %s\n", strings.Join(cfg.Capabilities.Types(), ", "))
			fmt.Fprintf(a.stdout, "  + would write %s (skipped under --dry-run)\n", entitlements.RelPath(cfg.AppName))
		}
		fmt.Fprintln(a.stdout, "No App Store Connect or GitHub changes were made.")
		return nil
	}

	var repo string
	if !*skipUpload {
		repo, _, err = a.resolveRepo(*repoFlag, cfg)
		if err != nil {
			return err
		}
	}
	var ghc *gh.Client
	if !*skipUpload {
		tok := gh.FindToken()
		if tok.Token == "" {
			return gh.ErrNoToken
		}
		ghc = gh.NewClient("", tok.Token)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	client := asc.NewClient("", creds.KeyID, creds.IssuerID, ecKey)

	progress := func(format string, v ...any) {
		if !a.g.JSON {
			fmt.Fprintf(a.stderr, format+"\n", v...)
		}
	}

	// Check GitHub access before creating Apple certificates, so a bad token
	// does not burn one of the limited distribution certificate slots.
	var pk *gh.PublicKey
	if ghc != nil {
		pk, err = ghc.GetPublicKey(ctx, repo)
		if err != nil {
			return fmt.Errorf("cannot access Actions secrets for %s: %w", repo, err)
		}
	}

	progress("Creating iOS distribution certificate...")
	cert, err := client.CreateDistributionCertificate(ctx, csrPEM)
	if err != nil {
		return err
	}
	der, err := cert.DER()
	if err != nil {
		return err
	}
	pw := *p12pw
	if pw == "" {
		pw, err = signing.RandomPassword(24)
		if err != nil {
			return err
		}
	}
	p12, err := signing.EncodeP12(rsaKey, der, pw)
	if err != nil {
		return err
	}
	if _, _, err := signing.DecodeP12(p12, pw); err != nil {
		return fmt.Errorf("p12 roundtrip check failed: %w", err)
	}
	certFile := filepath.Join(out, "distribution.cer")
	p12File := filepath.Join(out, "distribution.p12")
	pwFile := filepath.Join(out, "p12-password.txt")
	if err := writePrivate(certFile, der); err != nil {
		return err
	}
	if err := writePrivate(p12File, p12); err != nil {
		return err
	}
	if err := writePrivate(pwFile, []byte(pw+"\n")); err != nil {
		return err
	}

	progress("Looking up bundle ID %s...", cfg.BundleID)
	bundle, err := client.FindBundleID(ctx, cfg.BundleID)
	if err != nil {
		return err
	}
	bundleCreated := false
	if bundle == nil {
		progress("Registering bundle ID %s...", cfg.BundleID)
		bundle, err = client.CreateBundleID(ctx, cfg.AppName, cfg.BundleID)
		if err != nil {
			return err
		}
		bundleCreated = true
	}

	enabledCaps, skippedCaps, err := ensureBundleCapabilities(ctx, client, bundle.ID, cfg, progress)
	if err != nil {
		return err
	}

	entitlementsPath := ""
	if cfg.Capabilities.Enabled() {
		progress("Writing %s...", entitlements.RelPath(cfg.AppName))
		entitlementsPath, err = entitlements.Sync(a.g.Dir, cfg)
		if err != nil {
			return err
		}
	}

	profileName := fmt.Sprintf("zeromac %s AppStore %s", cfg.BundleID, time.Now().UTC().Format("20060102-150405"))
	progress("Creating App Store provisioning profile...")
	profile, err := client.CreateAppStoreProfile(ctx, profileName, bundle.ID, cert.ID)
	if err != nil {
		return err
	}
	profBytes, err := profile.Content()
	if err != nil {
		return err
	}
	profFile := filepath.Join(out, "appstore.mobileprovision")
	if err := writePrivate(profFile, profBytes); err != nil {
		return err
	}

	uploaded := []string{}
	if ghc != nil {
		secrets := []struct{ name, value string }{
			{"ASC_KEY_P8", string(creds.KeyPEM)},
			{"ASC_KEY_ID", creds.KeyID},
			{"ASC_ISSUER_ID", creds.IssuerID},
			{"IOS_DIST_P12_BASE64", base64.StdEncoding.EncodeToString(p12)},
			{"IOS_DIST_P12_PASSWORD", pw},
			{"IOS_PROVISION_PROFILE_BASE64", base64.StdEncoding.EncodeToString(profBytes)},
		}
		for _, s := range secrets {
			if err := ghc.PutSecret(ctx, repo, s.name, s.value, pk); err != nil {
				return fmt.Errorf("upload secret %s (signing files are saved in %s): %w", s.name, out, err)
			}
			uploaded = append(uploaded, s.name)
			progress("Uploaded secret %s", s.name)
		}
	}

	res := map[string]any{
		"ok": true, "command": "signing setup", "dry_run": false,
		"bundle_id": cfg.BundleID, "bundle_id_created": bundleCreated,
		"certificate": map[string]any{"id": cert.ID, "serial_number": cert.SerialNumber, "expiration_date": cert.ExpirationDate, "type": cert.CertificateType},
		"profile":     map[string]any{"id": profile.ID, "name": profile.Name, "uuid": profile.UUID, "expiration_date": profile.ExpirationDate},
		"files":       map[string]string{"private_key": keyFile, "csr": csrFile, "certificate": certFile, "p12": p12File, "p12_password": pwFile, "profile": profFile},
		"repo":        repo, "secrets_uploaded": uploaded,
	}
	if cfg.Capabilities.Enabled() {
		res["capabilities_enabled"] = enabledCaps
		res["capabilities_already_enabled"] = skippedCaps
		res["entitlements_path"] = entitlementsPath
	}
	if a.g.JSON {
		a.emit(res)
		return nil
	}
	fmt.Fprintf(a.stdout, "Signing ready for %s\n", cfg.BundleID)
	fmt.Fprintf(a.stdout, "  certificate %s (expires %s)\n", cert.ID, cert.ExpirationDate)
	fmt.Fprintf(a.stdout, "  profile     %s\n", profile.Name)
	if bundleCreated {
		fmt.Fprintf(a.stdout, "  bundle ID   registered\n")
	}
	if len(enabledCaps) > 0 {
		fmt.Fprintf(a.stdout, "  capabilities enabled: %s\n", strings.Join(enabledCaps, ", "))
	}
	if len(skippedCaps) > 0 {
		fmt.Fprintf(a.stdout, "  capabilities already enabled: %s\n", strings.Join(skippedCaps, ", "))
	}
	if entitlementsPath != "" {
		fmt.Fprintf(a.stdout, "  entitlements %s\n", entitlementsPath)
	}
	fmt.Fprintf(a.stdout, "  local files %s\n", out)
	if len(uploaded) > 0 {
		fmt.Fprintf(a.stdout, "  secrets     %d uploaded to %s\n", len(uploaded), repo)
	}
	fmt.Fprintln(a.stdout, "\nNext: zeromac ship")
	return nil
}

// writePrivate writes a signing file and forces mode 0600 even if it existed before.
func writePrivate(path string, data []byte) error {
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// ensureBundleCapabilities enables every configured capability on the bundle ID.
// Capabilities already present are skipped. No-op when none are configured.
func ensureBundleCapabilities(ctx context.Context, client *asc.Client, bundleResourceID string, cfg *config.Config, progress func(string, ...any)) (enabled, skipped []string, err error) {
	want := cfg.Capabilities.Types()
	if len(want) == 0 {
		return []string{}, []string{}, nil
	}
	progress("Checking bundle ID capabilities...")
	haveList, err := client.ListBundleIDCapabilities(ctx, bundleResourceID)
	if err != nil {
		return nil, nil, err
	}
	have := map[string]bool{}
	for _, c := range haveList {
		have[c.CapabilityType] = true
	}
	for _, capType := range want {
		if have[capType] {
			progress("Capability %s already enabled", capType)
			skipped = append(skipped, capType)
			continue
		}
		progress("Enabling bundle ID capability %s...", capType)
		var settings []asc.CapabilitySetting
		if capType == asc.CapabilityICloud {
			settings = asc.ICloudCloudKitSettings()
		}
		if _, err := client.EnableBundleIDCapability(ctx, bundleResourceID, capType, settings); err != nil {
			return enabled, skipped, err
		}
		enabled = append(enabled, capType)
	}
	return enabled, skipped, nil
}
