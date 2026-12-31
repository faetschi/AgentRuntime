# AgentRuntime

Bridge plugin: signs people in to this Pi Roam with a note signed by AgentRuntime's `edge`, gives them their role, and ends
the sign-ins of people who are no longer members. It has no page of its own.

With limited rights, users are Participants at the top of Pi Roam and Admins of a project of their own (`limited.ts`).

Tests: `node --test "test/*.test.ts"`. Those on Pi Roam's own test server are skipped unless its package is in
`node_modules` here, for Linux. They also run in the instance image:

```sh
docker run --rm --network none -v "$PWD/plugins/bridge:/src:ro" agentruntime-instance:dev bash -c 'cp -r /src ~/b && cd ~/b && ln -s /opt/pi-roam/node_modules && node --test test/limited.test.ts'
```
