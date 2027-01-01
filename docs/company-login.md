# Company login

**Goal:** people log in with their company account, and lose access when that account is closed.

**You need:**

- A running AgentRuntime with its [final domain](server.md).
- Admin rights at your identity provider, the service that runs your company accounts. It must support OpenID Connect, have an `https` address, and be reachable from the server.
- If its certificate comes from your company's own authority: [set that up](company-network.md#your-companys-own-certificate-authority) first.

We have tested this with Keycloak only. The steps for the others follow their documentation.

## 1. Register AgentRuntime at the identity provider

**Who may log in is decided there.** AgentRuntime lets in everyone the provider lets through. So restrict the app to some people or groups, or everyone in your company can log in.

| The provider asks for | Answer |
|---|---|
| Type | Web application with a client secret |
| Redirect address | `https://ai.company.com/oidc/callback`, with your domain. Add the port if it is not 443. |
| Flow | Authorization code. PKCE may be required. |
| Who may use it | Only the people or groups who should have access |

At the end you have three values: the **issuer** address, the **client ID** and the **client secret**.

<details>
<summary><b>Microsoft Entra ID</b></summary>

1. In the Entra admin center, open **App registrations → New registration**. Choose the account type for your own organisation only (**Single tenant**). Add the redirect address with the platform **Web**. ([Microsoft's guide](https://learn.microsoft.com/en-us/entra/identity-platform/quickstart-register-app))
2. Copy the **Application (client) ID** and the **Directory (tenant) ID**.
3. Under **Certificates & secrets**, add a client secret and copy its **Value**. Note when it expires: after that day nobody can log in. Then add a new secret to the **same** registration. With a new registration, everyone would count as a new person.
4. Open **Enterprise applications**, then your app. Under **Properties**, set **Assignment required?** to **Yes**. Under **Users and groups**, add who may log in. Under **Permissions**, choose **Grant admin consent**, or their logins fail. ([Microsoft's guide](https://learn.microsoft.com/en-us/entra/identity-platform/howto-restrict-your-app-to-a-set-of-users))
5. The issuer is `https://login.microsoftonline.com/<tenant ID>/v2.0`. Don't use `common` or `organizations`.

</details>

<details>
<summary><b>Keycloak</b></summary>

1. In your realm, open **Clients → Create client**. Choose the type OpenID Connect. Turn **Client authentication** on and keep **Standard flow**.
2. Set **Valid redirect URIs** to the redirect address, exactly.
3. Copy the secret from the **Credentials** tab.
4. **Keycloak lets every user of the realm use a client.** The safe way to restrict it is a realm that holds only the people who may log in, with **User registration** turned off. A role condition in the login flow is easy to get wrong: inside the forms step, it is skipped for people who are already logged in to Keycloak.
5. The issuer is `https://<keycloak>/realms/<realm>`.

[Keycloak's guide](https://www.keycloak.org/docs/latest/server_admin/)

</details>

<details>
<summary><b>Okta</b></summary>

Create an app integration of the type "OIDC, Web Application". Turn on the grant **Refresh Token**. Assign people or groups. The issuer is `https://<your org>.okta.com`. ([Okta's guide](https://help.okta.com/en-us/content/topics/apps/apps_app_integration_wizard_oidc.htm))

</details>

<details>
<summary><b>Google Workspace</b></summary>

Create an OAuth client of the type "Web application" in Google Cloud, with the consent screen set to **Internal**. The issuer is `https://accounts.google.com`. ([Google's guide](https://developers.google.com/identity/openid-connect/openid-connect))

Internal means everyone in your Workspace. You can restrict it in the Admin console under API controls. Google shows its consent screen at each login, because AgentRuntime needs that to notice when someone leaves.

</details>

## 2. Tell AgentRuntime

Put the three values into `.env` and run the [start command](reference.md#start-command) again:

```bash
AGENTRUNTIME_OIDC_ISSUER=https://login.microsoftonline.com/<tenant ID>/v2.0
AGENTRUNTIME_OIDC_CLIENT_ID=...
AGENTRUNTIME_OIDC_CLIENT_SECRET=...
```

**You should see** the button "Log in with your company account" on the login page.

## 3. Log in and get an instance

1. Log in with your company account. AgentRuntime creates a person for you and shows "You have no instances yet".
2. Look up the new user name. It comes from the provider, for example `joerg.mueller@company.com`.

   ```bash
   ar user list
   ```

3. Add yourself to an instance:

   ```bash
   ar member add it joerg.mueller@company.com
   ```

People without an instance are also on the overview of the [admin page](operations.md#the-admin-page).

**A company account is never joined to an existing local account,** even if the names are the same. If the name is taken, the new one gets a number (`-2`). The list shows `company` or `local` for each.

## Give everyone a personal instance

```bash
AGENTRUNTIME_PERSONAL_INSTANCES=on
```

Then the first login also creates an instance for the person, with an ID such as `joerg-mueller-k3f9xa`, and makes them its Admin. This happens only at someone's very first login. It doesn't happen for people who logged in before you turned it on, or again after you delete the instance.

## Turn off passwords

Password login stays on next to company login. Local accounts that existed before also keep working, **even after the person has left**. Disable each with `ar user disable <name>`, or turn off all passwords:

```bash
AGENTRUNTIME_LOCAL_LOGIN=off
```

If the provider is then down, nobody can log in. Commands on the server still work.

## When someone leaves

Disable or delete the account at the provider, as you would anyway. Access to AgentRuntime ends **within about 15 minutes**: it asks the provider about each session that often, and closes open connections when the provider says no.

**In a hurry,** run this. It works at once:

```bash
ar user disable <name>
```

Know the limits of the automatic way:

- **It needs a refresh token.** AgentRuntime asks for one if the provider offers it (`offline_access`). Without one, a session lasts until its 12 hours are over. The `edge` log says so.
- If the provider can't be reached, sessions also go on, for 12 hours at most.
- Removing someone only from the app's group may not reach a running session. Then it takes effect at their next login, at most 12 hours later.
- With Keycloak, signing someone out there doesn't end the session here. Disabling the account does.
- It doesn't touch the person's local account, if there is one.
- Programs the person left running in a team's instance go on until it restarts. `ar user disable` and `ar member remove` restart it.

## Good to know

- **Log out** ends the AgentRuntime session only. On a shared computer, also log out at the provider.
- The display name follows the company account at each login. The user name stays.
- If the provider is down, AgentRuntime still starts. Company login works again when the provider does.
- People with a company account have no password here. All other [commands](reference.md#people) work for them too.

## Where next

- [People, teams and rights](people.md)
- [When logging in fails](troubleshooting.md#logging-in-fails)
