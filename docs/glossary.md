# Glossary

One word for each thing. The guides use these words, and no others for the same thing.

| Word | Meaning |
|---|---|
| **Admin** | A member who may also give roles in an instance. Not the same as a platform admin. |
| **Agent** | The AI program in Pi Roam that does a task: it reads and writes files and runs commands. |
| **AI gateway** | An optional service for budgets, costs and more AI providers. The program is called Bifrost. |
| **AI provider** | A company or server that runs AI models, such as OpenCode or Anthropic. |
| **Backup** | A saved copy of an instance, or of the server's data. |
| **Bridge** | Our small plugin in Pi Roam that signs people in. |
| **Company login** | Logging in with the company account, over OpenID Connect. |
| **Default key** | The AI key in `.env`, for every instance without another one. |
| **edge, manager, egress** | The three services we wrote: login and routing, control of Docker, the way out. |
| **Identity provider** | The service with your company accounts, such as Microsoft Entra ID or Keycloak. |
| **Instance** | One container with Pi Roam, with its own files, network and members. |
| **Keep running** | A switch: the instance also runs when nobody uses it. |
| **Limited rights** | A switch: each User of an instance works in a project of their own, which protects from accidents. |
| **Local account** | A person with a password in AgentRuntime, not in the company's identity provider. |
| **Member** | A person who may open an instance. |
| **Named key** | An AI key that you add for some instances. |
| **Person** | Someone with an account. Commands say `user`. |
| **Personal instance** | An instance with one member. |
| **Pi Roam** | The open source program in each instance, where people and agents work together. |
| **Place** | One of the running instances the server may have at once. |
| **Platform admin** | A person who may use the admin page. |
| **Portal** | The page where people log in and see their instances. |
| **Service** | One of AgentRuntime's own containers: Caddy, edge, manager, egress, and the AI gateway if you use it. |
| **Start command** | The [command](reference.md#start-command) that builds and starts AgentRuntime. |
| **Team instance** | An instance with several members. They share everything in it. |
| **Token** | What an instance has in place of the AI key. It works only at egress. In a token limit: a piece of text, which AI providers count and charge for. |
| **User** | The normal role of a member in an instance. |
| **Virtual key** | A key that the AI gateway gives out, with allowed models and a budget in money, in tokens or both. |
| **Volume** | Storage that Docker keeps outside a container, so it survives a restart. |
