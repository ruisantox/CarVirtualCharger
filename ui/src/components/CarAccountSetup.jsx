import React from 'react';

export default function CarAccountSetup({
  selectedCarProvider,
  providerDisplayName,
  oauthStatus,
  isCarSetupExpanded,
  oauthRedirectUri,
  oauthAuthUrl,
  oauthCodeInput,
  oauthBusy,
  oauthFeedback,
  directTokenInput,
  testTokenOpen,
  onToggleExpanded,
  onCarProviderChange,
  onRedirectUriChange,
  onCodeInputChange,
  onDirectTokenChange,
  onToggleTestToken,
  onGenerateOAuthUrl,
  onExchangeOAuthCode,
  onSaveDirectToken,
  onClearToken,
}) {
  return (
    <section className="panel oauth-panel" aria-label="Car Account Setup">
      <div className="collapsible-header">
        <div className="collapsible-title-group">
          <span className="log-toolbar-title">Car Account Setup</span>
          <select
            id="car-provider-select"
            className="select-input"
            aria-label="Select car brand"
            value={selectedCarProvider}
            onChange={(e) => onCarProviderChange(e.target.value)}
          >
            <option value="volvo">Volvo (Energy API v2)</option>
            <option value="tesla">Tesla (Fleet API)</option>
          </select>
          <span
            className={`status-badge ${
              oauthStatus?.configured
                ? 'badge-ok'
                : oauthStatus?.has_client_creds
                  ? 'badge-warn'
                  : 'badge-muted'
            }`}
          >
            <span className="dot" />
            <span>
              {oauthStatus?.configured
                ? oauthStatus?.has_refresh_token
                  ? 'Connected (OAuth2)'
                  : 'Connected (Test Token)'
                : oauthStatus?.has_client_creds
                  ? 'Login Needed'
                  : 'Setup Needed'}
            </span>
          </span>
        </div>
        <button
          type="button"
          className="btn btn-sm"
          onClick={onToggleExpanded}
        >
          {isCarSetupExpanded ? 'Hide' : 'Configure'}
        </button>
      </div>

      {isCarSetupExpanded && (
        <>
          <p className="charge-control-desc">
            {selectedCarProvider === 'tesla' ? (
              <>
                Connect with <strong>OAuth2</strong>: set <code>enable_tesla: true</code>,{' '}
                <code>tesla_vin</code>, <code>tesla_region</code> (<code>eu</code> /{' '}
                <code>na</code> / <code>ap</code> / <code>cn</code>),{' '}
                <code>tesla_client_id</code>, and <code>tesla_client_secret</code> in Home
                Assistant Configuration (leave <code>tesla_refresh_token</code> blank), then
                authorize your Tesla account below.
              </>
            ) : (
              <>
                Connect with <strong>OAuth2</strong>: set <code>enable_volvo: true</code>,{' '}
                <code>volvo_vin</code>, <code>volvo_api_key</code>,{' '}
                <code>volvo_client_id</code>, and <code>volvo_client_secret</code> in Home
                Assistant Configuration (leave <code>volvo_refresh_token</code> blank), then
                authorize your Volvo ID below.
              </>
            )}
          </p>
          <div className="oauth-grid">
            <div className="oauth-field">
              <label htmlFor="oauth-redirect-uri">
                Redirect URI (must match {providerDisplayName} Developer Portal)
              </label>
              <div className="oauth-input-row">
                <input
                  id="oauth-redirect-uri"
                  type="text"
                  className="text-input oauth-input"
                  value={oauthRedirectUri}
                  onChange={(e) => onRedirectUriChange(e.target.value)}
                  placeholder="https://my.home-assistant.io/redirect/oauth"
                />
                <button
                  type="button"
                  className="btn btn-sm"
                  onClick={onGenerateOAuthUrl}
                  disabled={oauthBusy || !oauthStatus?.has_client_creds}
                >
                  Generate Login Link
                </button>
              </div>
            </div>
            {oauthAuthUrl && (
              <div className="oauth-link-row">
                <a
                  href={oauthAuthUrl}
                  target="_blank"
                  rel="noreferrer"
                  className="btn btn-sm btn-ctrl-on"
                >
                  Open {providerDisplayName} Login ↗
                </a>
                <span className="oauth-meta">
                  After signing in, copy the full URL from your browser address bar and paste it below.
                </span>
              </div>
            )}
            <div className="oauth-field">
              <label htmlFor="oauth-code-input">Redirected Callback URL or Authorization Code</label>
              <div className="oauth-input-row">
                <input
                  id="oauth-code-input"
                  type="text"
                  className="text-input oauth-input"
                  value={oauthCodeInput}
                  onChange={(e) => onCodeInputChange(e.target.value)}
                  placeholder="Paste https://my.home-assistant.io/redirect/oauth?code=...&state=..."
                />
                <button
                  type="button"
                  className="btn btn-sm btn-charge-active"
                  onClick={onExchangeOAuthCode}
                  disabled={oauthBusy || !oauthCodeInput.trim() || !oauthStatus?.has_client_creds}
                >
                  {oauthBusy ? 'Connecting…' : 'Connect Car Account'}
                </button>
              </div>
            </div>

            <div className="collapsible-sub">
              <button
                type="button"
                className="btn btn-sm collapsible-sub-toggle"
                onClick={onToggleTestToken}
              >
                {testTokenOpen ? 'Hide Test Access Token' : 'Test Access Token (optional override)'}
              </button>
              {testTokenOpen && (
                <div className="oauth-field">
                  <label htmlFor="volvo-direct-token-input">
                    {selectedCarProvider === 'tesla' ? (
                      <>If filled, PowerFlowCharger uses this Tesla Fleet API access token directly (preserves any stored refresh token).</>
                    ) : (
                      <>
                        If filled, PowerFlowCharger uses this token directly (preserves any stored refresh token; grab one at{' '}
                        <a
                          href="https://developer.volvocars.com/apis/test-access-tokens/"
                          target="_blank"
                          rel="noreferrer"
                        >
                          Volvo Test Access Tokens ↗
                        </a>
                        ).
                      </>
                    )}
                  </label>
                  <div className="oauth-input-row">
                    <input
                      id="volvo-direct-token-input"
                      type="password"
                      className="text-input oauth-input"
                      value={directTokenInput}
                      onChange={(e) => onDirectTokenChange(e.target.value)}
                      placeholder="Paste access token (with or without Bearer prefix)"
                    />
                    <button
                      type="button"
                      className="btn btn-sm btn-charge-active"
                      onClick={onSaveDirectToken}
                      disabled={oauthBusy || !directTokenInput.trim()}
                    >
                      {oauthBusy ? 'Saving…' : 'Use Token & Poll'}
                    </button>
                  </div>
                </div>
              )}
            </div>

            {oauthStatus?.configured && (
              <div className="oauth-link-row">
                <button
                  type="button"
                  id="clear-car-token-button"
                  className="btn btn-sm"
                  onClick={onClearToken}
                  disabled={oauthBusy}
                >
                  {oauthBusy ? 'Clearing…' : 'Disconnect / Clear Token'}
                </button>
                <span className="oauth-meta">
                  Removes stored tokens from memory and <code>/data/{selectedCarProvider}_token.json</code>.
                </span>
              </div>
            )}

            {oauthFeedback && (
              <div className={`pair-feedback ${oauthFeedback.ok ? 'pair-feedback-ok' : 'pair-feedback-err'}`}>
                {oauthFeedback.text}
              </div>
            )}
          </div>
        </>
      )}
    </section>
  );
}
