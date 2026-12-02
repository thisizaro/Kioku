# Connect Claude

You need the connector URL that `kioku user create` (or `kioku token rotate --label claude-connector`) printed: `https://<host>/mcp/u/<token>`. It must be a public https URL; Claude cannot reach `localhost`. Treat the URL as a password: anyone who has it can read and change your learning data.

The menu names below come from ARCHITECTURE section 15.5 and are unverified against the current Claude apps; if they have moved, look for custom connectors in Claude's settings.

1. In Claude on the web or desktop: **Customize > Connectors > Add custom connector**.
2. Name it `Kioku`, paste the connector URL, and choose **No sign-in** (the token in the URL is the authentication).
3. Open the connector's tool permissions and set every Kioku tool to **Always allow**. Voice lessons stop for each approval prompt otherwise.
4. Check the connection. In a new chat with the connector enabled, say "Call Kioku's ping tool." Claude should answer with the server time in UTC and IST ("Kioku is reachable. ...").
5. Check a lesson. Say "Let's practise Japanese." Claude should call `start_session` before its first teaching reply and mention your streak or last lesson.

If step 4 fails:

```sh
curl https://<host>/readyz          # {"ok":true} means the server and database are up
```

- A 401 in the server logs means the token is wrong, revoked or was created with another `TOKEN_PEPPER`. Rotate it ([token-rotation.md](token-rotation.md)) and update the connector URL.
- A 403 with `forbidden host` means the URL's host is not in `ALLOWED_HOSTS`; the log line `host rejected` names it.
- Every tool call writes one `tool_call` line to the server log with `ok` and `duration_ms`. In Cloud Logging, filter on `jsonPayload.message="tool_call"`.
