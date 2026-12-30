# Cluster locale di prova

## Strumenti e versioni provate (2026-12-04, macOS arm64)

| Cosa | Versione |
|---|---|
| k3d | 5.9.0 |
| k3s | v1.35.5+k3s1 (Traefik disattivato); v1.34.13+k3s1 e v1.37.4+k3s1 con `K3S_IMAGE` |
| Gateway API | v1.6.1, canale standard |
| agentgateway (chart e CRD) | v1.8.1 |
| Envoy Gateway, al posto di agentgateway | v1.10.1 |
| Backend di prova | `traefik/whoami:v1.11.0` |
| Dex | `ghcr.io/dexidp/dex:v2.46.1` |
| kubectl / Helm | 1.36.1 / 4.3.1 |
| Colima | 0.10.3 |

## Motore Docker

Serve un motore su cui k3d funzioni. Con Kiri la creazione fallisce (`failed to start node 'k3d-varco-tools'`). Provato con un profilo Colima dedicato, che lascia invariato il contesto Docker attivo:

```sh
colima start -p varco --cpu 4 --memory 4 --disk 30 --runtime docker --activate=false
export DOCKER_HOST=unix://$HOME/.colima/varco/docker.sock
```

Dopo aver spento e riacceso tutto, il proxy può non partire e il log mostra risposte DNS ignorate. Nella prova del 2026-12-05 mancava un modulo nella macchina virtuale:

```sh
colima ssh -p varco -- sudo modprobe br_netfilter
kubectl -n apim delete pod -l gateway.networking.k8s.io/gateway-name=varco
```

## Uso

```sh
./dev/cluster/up.sh      # crea o aggiorna
./dev/cluster/check.sh   # 401 senza chiave o con chiave errata, 200 con la chiave
export KUBECONFIG=$PWD/.local/kubeconfig
```

- `K3S_IMAGE=rancher/k3s:v1.37.4-k3s1 PROXY_REPLICAS=3 ./dev/cluster/up.sh` crea il cluster con un'altra versione di Kubernetes e con più repliche del proxy; valgono anche per `e2e.sh` e per `update.sh`. Da k3s 1.37 il cluster ha già una Gateway API sua: `up.sh` la disattiva.
- `BACK=1 IMPLEMENTATION=envoy-gateway ./dev/cluster/update.sh 0.6.0-rc.2` installa una versione pubblicata su un cluster suo, la aggiorna al codice di questo albero mentre arrivano richieste, torna indietro e aggiorna di nuovo. Fallisce se una richiesta senza chiave riceve 200 o se serve un passo a mano. I risultati restano in `.local/update`.
- API di prova: `http://127.0.0.1:18080/echo`, header `Host: localhost` e `Authorization: Bearer <chiave>`.
- `.local/` (fuori da git) contiene kubeconfig, chiave, segreto del client OIDC e database; nel cluster c'è solo l'hash della chiave.
- Il kubeconfig predefinito non viene modificato.

## Pannello e login

`up.sh` installa anche Dex (`dex.sh`) e i permessi (`permissions.sh`), entrambi ripetibili da soli su un cluster già creato. Varco gira sulla macchina, dalla radice del repository, e chiede i permessi al cluster di `KUBECONFIG`:

```sh
kubectl -n dex port-forward service/dex 5556:5556   # in un altro terminale
make build && KUBECONFIG=$PWD/.local/kubeconfig bin/varco -config dev/cluster/varco.yaml
bin/varco -config dev/cluster/varco.yaml sessions revoke --all
```

Fuori da un cluster `KUBECONFIG` è obbligatorio: il kubeconfig predefinito non viene mai letto. Per lavorare sul pannello con Vite si usa invece `dev/cluster/varco-vite.yaml`, con `npm --prefix web run dev` e `http://localhost:5173`.

Login da `http://localhost:8080/auth/login` (usare `localhost`, non `127.0.0.1`: i cookie e il ritorno da Dex seguono `publicURL`).

Utenti statici di Dex, **credenziali di prova solo locali**:

| Utente | Password | Uso previsto | Gruppo |
|---|---|---|---|
| `editor@example.com` | `varco-local-editor` | lettura e modifica | `editors` |
| `viewer@example.com` | `varco-local-viewer` | sola lettura | `viewers` |
| `nobody@example.com` | `varco-local-nobody` | nessun permesso | nessuno |
| `developer@example.com` | `varco-local-developer` | Sviluppatore: vede solo `orders` e `payments`, chiede l'accesso | nessuno |
| `approver@example.com` | `varco-local-approver` | decide le richieste per `orders` e `payments` | nessuno |

I permessi vengono dalle due `Role` del chart (`deploy/chart/templates/people/`, `varco-read` e `varco-edit`), che il prodotto installa senza `RoleBinding`. I binding dei tre utenti, solo per il cluster di prova, sono in `permissions.yaml`: assegnati per utente, con il prefisso `oidc:`. Il kubeconfig locale è di amministratore; in un cluster il `ServiceAccount` di Varco ha i permessi generati dal chart (`deploy/chart`), tra cui `subjectaccessreviews`.

Lo Sviluppatore e l'approvatore usano i `Role` di esempio del chart (`deploy/chart/examples/developer.yaml` e `approver.yaml`, nomi `varco-developers-shop` e `varco-approvers-shop`), che `permissions.sh` applica dopo aver sostituito soltanto le due persone dell'esempio e i nomi dei loro binding. L'approvatore non ha `varco-read`: con il solo minimo da Sviluppatore (`get` per nome, `update` per nome e `create` su `keys`) Varco lo tratta da Sviluppatore e gli elenca anche le richieste da decidere, come dice `approver.yaml`.

Dex tiene tutto in memoria, quindi un suo riavvio chiude i login in corso ma non le sessioni di Varco. Il segreto del client è uno per copia del repository: eseguendo `dex.sh` da un'altra copia, Dex passa a quello nuovo.

## Deploy di un'API

Con Varco in funzione come sopra, `up.sh` ha già installato le CRD e il `Gateway` ammette i `ListenerSet`. `varco.yaml` lo configura con il driver `core`: solo API Pubbliche in HTTP verso un servizio interno, sull'host `api.example.test`.

```sh
kubectl apply -f dev/cluster/public-api.yaml
kubectl -n apim wait api/demo --for=jsonpath='{.status.state}'=ready --timeout=60s
curl -H 'Host: api.example.test' http://127.0.0.1:18080/demo    # 200, senza chiave
kubectl -n apim delete -f dev/cluster/public-api.yaml           # prima la rotta, poi il ListenerSet
```

Il `ListenerSet` di Varco prende l'intero host, quindi `api.example.test` deve essere solo di Varco ([host dedicati](../../docs/host-dedicati.md)). Per questo la rotta di prova dichiara l'host `localhost`: senza host servirebbe anche `api.example.test`, e il Deploy sarebbe rifiutato con `hostInUse`.

## API protette

`varco-agentgateway.yaml` configura lo stesso `Gateway` con il driver `agentgateway`: API Pubbliche e Protette. Per ogni host Varco crea il `ListenerSet`, una policy di riserva «nega tutto» (`<listenerset>-deny`) e solo dopo che è accettata le rotte; per ogni API una `ConfigMap` con i soli hash delle Chiavi (`varco-<api>-keys`) e una policy (`varco-<api>-auth`). Le Chiavi sono le `Key` dei `Consumer` presenti in `spec.access`.

```sh
bin/varco -config dev/cluster/varco-agentgateway.yaml
curl -H 'Host: api.example.test' http://127.0.0.1:18080/orders                                  # 401
curl -H 'Host: api.example.test' -H "Authorization: Bearer $KEY" http://127.0.0.1:18080/orders  # 200, la Chiave non arriva al backend
```

Il driver riconosce le policy di altri che prevalgono su quella di Varco (`apiKeyAuthentication` sulla stessa rotta, sul `ListenerSet` dell'host o sul `Gateway` con `strategy.inheritance: Override`, e `transformation`/`extProc`/`extAuth` in fase `PreRouting` su `Gateway` o `ListenerSet`; provate sul cluster il 2026-12-11, vedi `docs/research/agentgateway.md` sezione 10; basic, jwt, `directResponse` e una policy su una regola non sono conflitti): la rotta viene tolta, non viene scritta mentre la policy c'è, e l'API va in errore `foreignPolicy` con il nome della policy. Varco non la modifica né la cancella; cancellata, l'API riparte. Un'API Protetta è `ready` solo dopo che una richiesta senza Chiave, inviata a `probeAddress` (qui `127.0.0.1:18080`, la porta pubblicata da k3d: `probePort`), riceve 401; se il Gateway non risponde resta `waiting`, se risponde 200 la rotta viene tolta (`probeFailed`). Con Varco spento le Chiavi non si aggiornano: una Chiave revocata nel frattempo resta valida finché Varco non riparte. Le API Pubbliche non hanno prova.

Misura del 2026-12-06 (agentgateway 1.8.1, `Override` sul `Gateway` con `apiKeyAuthentication: Permissive`, creata dopo il deploy, richieste senza Chiave ogni 10 ms): senza Varco la richiesta passa da 401 a 200 circa 60 ms dopo l'apply; con Varco la rotta sparisce (404) 65-80 ms dopo l'apply e in 5 prove su 5 non è stato visto alcun 200. Dopo la guardia (un controller con coda propria che toglie la rotta a ogni evento di una policy rivale), su 30 prove (10 + 20, 12.481 richieste senza Chiave ogni 5 ms) 4 richieste hanno avuto 200, in 2 prove su 30 (2 richieste a 7-8 ms di distanza, 18-33 ms dopo la policy); nelle altre 28 nessuna. La rotta è stata cancellata 7-27 ms dopo la policy (mediana 18-20) e il primo 404 è arrivato 24-40 ms dopo. La finestra non è zero. Il test è `TestTheWindowOfAPolicyOfOthers`. Una prova precedente, con un sondaggio più fitto (3 ms) e il cluster sotto stress, ha visto un 200 per circa 200 ms: la finestra non è zero, è dell'ordine del tempo che il proxy impiega ad applicare la policy. Una policy di altri creata prima del deploy non fa mai scrivere la rotta. Una policy che perde il pareggio (più recente della nostra, stesso campo) non apre nulla e viene ignorata.

## End to end test

`e2e.sh` checks Varco and agentgateway together, over real traffic; with `IMPLEMENTATION=envoy-gateway` it does so with Envoy Gateway, with the verifier in the cluster. It is not part of `make test`: it needs Docker, `k3d`, `kubectl`, `helm` and `go`, and takes a few minutes.

```sh
make test-cluster                        # or dev/cluster/e2e.sh
E2E_CLUSTER=varco dev/cluster/e2e.sh     # on an existing cluster, such as the one of every day
```

- Without `E2E_CLUSTER` the script creates the cluster `varco-e2e` with `up.sh` (same pinned versions, no Dex), on a free port of 127.0.0.1 that it picks itself (port 80 and 18080 are never assumed), runs the test and deletes the cluster. It deletes only a cluster that it created, never `varco`, and `E2E_KEEP=1` keeps even that. If the cluster already exists the script uses it, leaves it in place and reads the published port from its load balancer.
- The test is `cmd/varco/agentgateway_cluster_test.go`, built with the tag `cluster` (`go test -tags cluster`), so `go test ./...` skips it. It starts Varco in its own process, through the same `run()` as the binary, with a configuration like `varco-agentgateway.yaml`, and `probeAddress` is `127.0.0.1` with the port that k3d publishes: the probe of an API reaches the Gateway from the machine where Varco runs, like a request from outside.
- There is no Dex and no browser. The login uses the OIDC provider that the tests of the repository already have (`internal/oidctest`): it signs a token for `editor@example.com`, which `permissions.yaml` binds to the Role `varco-edit`. Nothing changes in Varco: it only sees an issuer, and the permissions still come from the cluster.
- What it checks: deploy of a protected API until `ready`; `401` without a key and with a wrong one; `200` with a valid key, and the key does not reach the backend; a public API `ready` with `200`; revocation (`401` after it, the `Key` gone, the other key still valid); deleting a consumer (its keys, its access, `401` for its key); withdraw (`404`); delete of the APIs (the namespace holds exactly what it held before, the `ListenerSet` and the fallback policy included); a policy of others that opens the Gateway (`Override`, `Permissive`) before the deploy (error `foreignPolicy`, no route, `404` and never a `200` in 5 seconds) and after it (error `foreignPolicy`, then `404`).
- `TestAccessRequestsOnAGateway` (`cmd/varco/agentgateway_requests_cluster_test.go`) runs the access requests with three people on the same Varco, each with a login of its own (the provider of the tests signs the email `developer@example.com` or `approver@example.com`, which `permissions.sh` binds to the example Roles of the chart). It deploys `orders`, `payments` and `catalog`; the Developer sees only the first two (`/catalog/catalog` is `404`) and is not allowed to decide; asks for `orders` with the application `shop-web`; the approver sees the request and approves it; the controller creates the Consumer with the Developer as owner and the Access on `orders`, and no Key; the Developer creates a Key (the value is shown once), which gets `200` on `orders`, `401` without it and `401` on `payments`; a rotation (the second Key works before the first is revoked, 278 and 333 requests every 5 ms on the new Key during the revocation, all `200`); the sixth Key with the default limit of 5 answers `409 keyLimitReached`; the Developer asks for `payments`, an Operator withdraws it, and the controller closes the request as rejected, by `varco-controller`, with `API no longer available` and a `statusReason` with code `apiUnavailable`. `e2e.sh` on an existing cluster also applies the CRDs again, so that a cluster made before the `AccessRequest` has it.
- `TestHTTPSOnAGateway` serves a host with HTTPS: the test makes a throwaway authority and certificates with Go's crypto (nothing is kept), puts them in the Secret `e2e-tls` of the namespace `apim`, and forwards the port 443 of the proxy with `kubectl port-forward` (the cluster does not publish it), for itself and for the probe of Varco (`probePort`). It checks a Protected and a Public API `ready` after a verified 401, `401`/`200` over TLS, then swaps the Secret for an expired certificate, one for another name, one of an unknown authority, an unreadable one and none at all: every API of the host goes to `error` `certificateInvalid` within the interval (10 seconds, the least the configuration allows), route and policies stay, no request without a key is let in (a sampler asks every 50 ms), and the APIs are `ready` again without a deploy when the Secret is good.
- `TestTheTrafficOfAnAPIOnAGateway` (`cmd/varco/traffic_cluster_test.go`) installs the Prometheus of `deploy/chart/examples/prometheus.yaml` in the namespace `monitoring`, with a shorter interval, sends requests that it counts and compares them with the Traffic tab and with the queries of the dashboard. It removes Prometheus at the end. With `E2E_STORE=1` it also checks the number of the requests over a shared limit. In `E2E_LOGS` it leaves the series of the proxies (`metrics-*.txt`).
- `TestThePanelInSeveralReplicas` (`E2E_POSTGRESQL=1`, part `panel-replicas`) is the only one that installs Varco **in** the cluster, with `helm` and the release `panel`, beside a PostgreSQL with a password and TLS (`postgresql.yaml`). It starts on SQLite, moves to PostgreSQL with 20,000 entries of history, asks everything of the replica that does not lead, updates under load, kills and suspends the one that leads, stops PostgreSQL, and goes back to the volume. There is no login: the sessions are written in the databases.
- Measures of 2026-12-21 (Mac arm64, Colima 4 CPU/4 GB, existing cluster `varco`, one test at a time, so with no cluster creation and no download): `TestAccessRequestsOnAGateway` 64.7 s and 76.7 s in two runs, and 68.3 s and 63.8 s in two more after the two fixes of the list of requests and of `statusReason` (deploying the three APIs 19 s, approval 2 s, first Key 3 s, rotation 18-20 s, limit 4 s, withdrawal 3-4 s). The tests of the part `keys` together (`TestProtectedAPIsOnAGateway` 126 s, `TestRateLimitOnAGateway` 134 s, `TestAccessRequestsOnAGateway` 77 s, the other two stopped early, see below) took 549 s; the new test adds about a minute and a quarter. With the creation of the cluster, which `up.sh` makes in a few minutes, the part stays well inside the 20 minutes aimed at (the job has a timeout of 25), so there is no third part: the default list of `e2e.sh` is still the union of the two parts.
- Not proven: the part `keys` was not run as a whole on a GitHub runner (the workflow is disabled) nor on a freshly created cluster, and the figures above are those of one machine; two of its older tests failed on this cluster for reasons that are its own and not of the change (`TestExternalBackendsOnAGateway` expects the pod of the namespace `outside`, which this older cluster lacks; `TestAValidKeyIsNeverRefusedWhileTheAddressChanges` expects the namespace to hold no Consumer and this cluster has one of the day-to-day use); one replica of Varco; the limit of Keys with the default 5 only, not a limit changed by an Operator (`maxKeys`); no browser, no real Dex (the login is the one of the tests); the 30 seconds of the cache of the lists are waited for, not measured.

A failure prints the stage that failed, what was seen last and the tail of the log of Varco. In `E2E_LOGS` (`.local/e2e` by default) the script leaves `varco.log`, `go-test.log` and, after a failure, the resources, events, description and logs of the pods.

The workflow `.github/workflows/cluster.yml` runs the same script on the standard `ubuntu-24.04` runner, with `k3d` 5.9.0 downloaded and checked against a checksum, for the pull requests that touch `cmd/`, `internal/`, `api/`, `deploy/`, `dev/`, `go.mod`, `go.sum` or the workflow itself. The filter is a step of the workflow and not a `paths:` key: the workflow always reports, and the job `Cluster` is skipped when nothing relevant changed, which a required check accepts. The job has a timeout of 25 minutes and uploads the logs as the artifact `cluster-logs` when it fails.

## Spegnere

Spegnere o eliminare:

```sh
k3d cluster stop varco     # oppure: k3d cluster delete varco
colima stop -p varco       # oppure: colima delete -p varco
```

## Chart Helm

`deploy/chart` installa Varco nel cluster (README del chart, in inglese). Il test end to end (`e2e.sh`) fa girare Varco con i permessi che il chart genera per `e2e-values.yaml`, non con quelli di amministratore: una regola mancante nel chart fa fallire il test (`E2E_ADMIN=1` per tornare al vecchio modo). Il filtro `deploy/` del workflow `Cluster` lo avvia sulle PR che toccano il chart; `make lint-chart` (job `Chart` di CI) non ha bisogno del cluster.

Prova di un'installazione vera su un cluster di prova (le CRD vengono da `up.sh` con `kubectl`: su un cluster che il chart non ha creato vanno cancellate prima, oppure si usa `--take-ownership`; il `Gateway` di prova ammette `ListenerSet` solo da `apim`, quindi la release va in `apim`, con un nome diverso da `varco`, che usa già il proxy):

```sh
make image IMAGE=varco:chart && k3d image import varco:chart -c <cluster>
kubectl -n apim create secret generic varco-oidc --from-file=clientSecret=.local/oidc-client-secret
helm install panel deploy/chart -n apim -f <valori con image.repository=varco, tag=chart, pullPolicy=Never>
RELEASE=panel NAMESPACE=apim dev/chart/can-i.sh   # permessi del ServiceAccount, voce per voce
```
