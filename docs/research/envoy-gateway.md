# Envoy Gateway: compatibilità con le capacità di Varco

Ricerca sulla compatibilità con Envoy Gateway. Data: 2026-12-04.

**Metodo.** Solo fonti primarie: sorgente di Envoy Gateway al tag `v1.10.0`, documentazione ufficiale, sorgente di Envoy `v1.40.0`, Gateway API `v1.6.1`, agentgateway `v1.7.0`. **Le sezioni da 1 a 9 non sono state provate su un cluster**: i comportamenti sono letti da codice e documentazione. Ciò che è stato provato, con la 1.10.1, è nella [sezione 10](#10-provato-sul-cluster), che prevale dove differisce. Le affermazioni segnate **[DEDOTTO]** sono conseguenze ricavate dalle fonti ma non dichiarate da esse; quelle segnate **[NON VERIFICATO]** non hanno conferma.

Abbreviazioni nei link: `EG` = `https://github.com/envoyproxy/gateway/blob/v1.10.0`, `AGW` = `https://github.com/agentgateway/agentgateway/blob/v1.7.0/controller`.

## 1. Versioni e identificativi

| Dato | Valore | Fonte |
|---|---|---|
| Ultima release | `v1.10.0` (2026-11-06). La `v1.9.4` (2026-11-17) è più recente per data ma è una patch del ramo precedente | [release latest](https://github.com/envoyproxy/gateway/releases/latest), [v1.10.0](https://github.com/envoyproxy/gateway/releases/tag/v1.10.0), [v1.9.4](https://github.com/envoyproxy/gateway/releases/tag/v1.9.4) |
| Gateway API compilata in v1.10 e v1.9 | `v1.6.1` (v1.8: `v1.5.1`) | [matrice di compatibilità](https://gateway.envoyproxy.io/news/releases/matrix/), [go.mod](https://github.com/envoyproxy/gateway/blob/v1.10.0/go.mod#L78) |
| Kubernetes per v1.10 | 1.34 – 1.37; Envoy Proxy 1.40 | [matrice](https://gateway.envoyproxy.io/news/releases/matrix/) |
| `controllerName` | `gateway.envoyproxy.io/gatewayclass-controller` (predefinito, configurabile) | [envoygateway_types.go#L19](https://github.com/envoyproxy/gateway/blob/v1.10.0/api/v1alpha1/envoygateway_types.go#L19), [quickstart.yaml](https://github.com/envoyproxy/gateway/blob/v1.10.0/examples/kubernetes/quickstart.yaml) |
| Gruppo delle estensioni | `gateway.envoyproxy.io/v1alpha1` | [API reference](https://gateway.envoyproxy.io/docs/api/extension_types/) |

La Gateway API ha già una [v1.7.0](https://github.com/kubernetes-sigs/gateway-api/releases/tag/v1.7.0) (2026-10-29), che la matrice di Envoy Gateway non elenca: la compatibilità con quei CRD è **[NON VERIFICATO]**.

Aggiornando a v1.10, i CRD Gateway API 1.6 vanno installati prima del controller ([guida Helm](https://gateway.envoyproxy.io/docs/install/install-helm/)).

## 2. Chiavi API

Risorsa: `SecurityPolicy`, campo `spec.apiKeyAuth` ([task](https://gateway.envoyproxy.io/docs/tasks/security/apikey-auth/), [api_key_auth_types.go](https://github.com/envoyproxy/gateway/blob/v1.10.0/api/v1alpha1/api_key_auth_types.go#L14-L68)).

| Campo | Significato |
|---|---|
| `credentialRefs[]` | Secret `Opaque`. Ogni voce di `data` è: nome = client ID, valore = chiave |
| `extractFrom[]` | Obbligatorio. Ogni elemento ha esattamente uno tra `headers`, `params`, `cookies` |
| `forwardClientIDHeader` | Header con il client ID aggiunto alla richiesta |
| `sanitize` | Rimuove la chiave prima di inoltrare |

Target ammessi: `Gateway`, `ListenerSet`, `HTTPRoute`, `GRPCRoute` (`TCPRoute`/`UDPRoute` solo per autorizzazione su IP), nello stesso namespace della policy ([securitypolicy_types.go](https://github.com/envoyproxy/gateway/blob/v1.10.0/api/v1alpha1/securitypolicy_types.go#L38-L111), [concetto](https://gateway.envoyproxy.io/docs/concepts/gateway_api_extensions/security-policy/)). `sectionName` permette di scegliere un listener o una singola regola della rotta (stessa fonte).

### 2.1 Hash o testo in chiaro

**Solo testo in chiaro** (il base64 del Secret non è un hash). Il controller copia il valore del Secret così com'è nella configurazione di Envoy ([securitypolicy.go#L3096-L3155](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/securitypolicy.go#L3096-L3155), [api_key_auth.go](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/xds/translator/api_key_auth.go#L136-L145)), e il filtro Envoy accetta soltanto `key` e `client`, senza campi per un hash ([proto](https://github.com/envoyproxy/envoy/blob/v1.40.0/api/envoy/extensions/filters/http/api_key_auth/v3/api_key_auth.proto)).

Per `Authorization: Bearer <chiave>` il valore nel Secret va scritto senza `Bearer ` ([task](https://gateway.envoyproxy.io/docs/tasks/security/apikey-auth/)); il filtro Envoy toglie il prefisso dall'header ricevuto ([api_key_auth.cc#L51](https://github.com/envoyproxy/envoy/blob/v1.40.0/source/extensions/filters/http/api_key_auth/api_key_auth.cc#L51)).

### 2.2 Più chiavi per Consumatore

Non esiste un oggetto "consumatore": esiste solo la coppia client ID → chiave ([codice](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/securitypolicy.go#L3112-L3141)).

- Un client ID ripetuto in più Secret viene **ignorato dopo il primo**, senza errore. Quindi ogni chiave richiede un client ID distinto, per esempio `<consumatore>.<idchiave>`.
- Lo stesso **valore** di chiave su due client ID nella stessa policy produce l'errore `duplicated API key`, e le rotte della policy rispondono 500 (vedi §4).
- Il raggruppamento chiave → Consumatore va tenuto da Varco (convenzione di nomi, label o annotazioni) **[DEDOTTO]**.
- Un Secret Kubernetes è limitato a [1 MiB](https://kubernetes.io/docs/concepts/configuration/secret/).

### 2.3 Accesso concesso per HTTPRoute

`apiKeyAuth` non ha un elenco di client ammessi: vale chiunque abbia una chiave nei Secret referenziati ([tipi](https://github.com/envoyproxy/gateway/blob/v1.10.0/api/v1alpha1/api_key_auth_types.go#L14-L38)). Il filtro Envoy ha `allowed_clients` ([proto](https://github.com/envoyproxy/envoy/blob/v1.40.0/api/envoy/extensions/filters/http/api_key_auth/v3/api_key_auth.proto)), ma l'API di Envoy Gateway non lo espone.

| Schema (una `SecurityPolicy` per `HTTPRoute`) | Come si concede l'accesso | Note |
|---|---|---|
| **A. Un Secret per Consumatore** (consigliato) **[DEDOTTO]** | Aggiungere il Secret a `credentialRefs` | Rotazione toccando solo il Secret; chiavi non duplicate. Un Secret referenziato mancante manda l'intera rotta in 500 |
| B. Un Secret per rotta | Copiare le chiavi dei Consumatori ammessi | Chiavi duplicate nel cluster, più scritture per revoca |
| C. Secret comuni + `authorization` sull'header del client | `authorization.defaultAction: Deny` e regole `principal.headers` sull'header indicato in `forwardClientIDHeader` | Da provare |

Elementi a sostegno di C: `api_key_auth` gira prima di RBAC ([httpfilters.go#L119-L146](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/xds/translator/httpfilters.go#L119-L146)) e **imposta** l'header, sovrascrivendo quello inviato dal client ([api_key_auth.cc#L180](https://github.com/envoyproxy/envoy/blob/v1.40.0/source/extensions/filters/http/api_key_auth/api_key_auth.cc#L180)). `principal.headers` confronta solo valori esatti, massimo 256 per header; esiste anche `cel` ([authorization_types.go](https://github.com/envoyproxy/gateway/blob/v1.10.0/api/v1alpha1/authorization_types.go#L44-L244)). La combinazione completa è **[NON VERIFICATO]**.

Rotta senza Consumatori ammessi: usare una policy con solo `authorization.defaultAction: Deny` (nega tutto, [tipi](https://github.com/envoyproxy/gateway/blob/v1.10.0/api/v1alpha1/authorization_types.go#L12-L30)). L'effetto di `credentialRefs: []` è **[NON VERIFICATO]**. Un Secret senza chiavi utilizzabili fa rifiutare le richieste ([note v1.10.0](https://gateway.envoyproxy.io/news/releases/notes/v1.10.0/)).

**Versione minima.** La v1.10.0 corregge un difetto per cui una rotta con Secret vuoto accettava le chiavi di un'altra rotta dello stesso listener ([note](https://github.com/envoyproxy/gateway/blob/v1.10.0/release-notes/v1.10.0.yaml)). Il codice della [v1.9.4](https://github.com/envoyproxy/gateway/blob/v1.9.4/internal/xds/translator/api_key_auth.go) contiene la stessa correzione; non usare versioni precedenti senza controllare **[NON VERIFICATO per le altre patch]**.

`credentialRefs` può puntare a un altro namespace solo con `ReferenceGrant` ([buildAPIKeyAuth](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/securitypolicy.go#L3102-L3118), [validateSecretRef](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/validate.go#L1372-L1401)).

### 2.4 Precedenza e conflitti

- Ordine: regola della rotta > rotta > listener > `Gateway` (per `ListenerSet`: listener del set > set > Gateway). Senza `mergeType` vale **solo la policy più specifica** ([concetto](https://gateway.envoyproxy.io/docs/concepts/gateway_api_extensions/security-policy/)).
- Due policy sullo stesso target: vince la più vecchia (a parità, ordine alfabetico); l'altra ha `Accepted=False`, `Conflicted` (stessa fonte, [codice](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/securitypolicy.go#L1202-L1260)).
- `mergeType` (`StrategicMerge` o `JSONMerge`) solo su policy che puntano a rotte; fonde con la policy genitore ([tipi](https://github.com/envoyproxy/gateway/blob/v1.10.0/api/v1alpha1/securitypolicy_types.go#L58-L68)).

Conseguenza **[DEDOTTO]**: per ogni rotta serve **un unico oggetto** `SecurityPolicy` che contenga tutta la sicurezza (chiavi, CORS, autorizzazione). Una seconda policy non si somma.

## 3. Limite di richieste per API

Risorsa: `BackendTrafficPolicy`, campo `spec.rateLimit`, con `local` e/o `global`; `type` è deprecato ([ratelimit_types.go](https://github.com/envoyproxy/gateway/blob/v1.10.0/api/v1alpha1/ratelimit_types.go#L12-L75), [concetto](https://gateway.envoyproxy.io/docs/concepts/rate-limiting/)).

| | `local` | `global` |
|---|---|---|
| Ambito del contatore | Ogni replica di Envoy ([task](https://gateway.envoyproxy.io/docs/tasks/traffic/local-rate-limit/)) | Condiviso tra le repliche ([task](https://gateway.envoyproxy.io/docs/tasks/traffic/global-rate-limit/)) |
| Dipendenze | Nessuna | Servizio Envoy Ratelimit (distribuito da EG) e Redis (a carico dell'installatore); configurazione `EnvoyGateway.rateLimit.backend` ([task](https://gateway.envoyproxy.io/docs/tasks/traffic/global-rate-limit/), [tipi](https://github.com/envoyproxy/gateway/blob/v1.10.0/api/v1alpha1/envoygateway_types.go#L737-L849)) |
| Regole | Massimo 16 | Massimo 256 |
| Solo qui | | `cost.response`, `limit.fromMetadata`, `shadowMode` |

Campi di una regola: `limit.requests`, `limit.unit` (`Second`, `Minute`, `Hour`, `Day`, `Week`, `Month`, `Year`), `clientSelectors[]` (`headers`, `methods`, `path`, `sourceCIDR`, `queryParams`), `shared`, `cost` ([tipi](https://github.com/envoyproxy/gateway/blob/v1.10.0/api/v1alpha1/ratelimit_types.go#L94-L480)).

- Senza `clientSelectors` il limite vale per tutto il traffico della rotta; su un `Gateway`, ogni rotta ha comunque il proprio contatore ([tipi](https://github.com/envoyproxy/gateway/blob/v1.10.0/api/v1alpha1/ratelimit_types.go#L94-L110)).
- In `local` è ammessa al massimo una regola senza selettori (il limite di base; se manca è di fatto illimitato) e le unità delle altre regole devono essere multiple della sua ([codice](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/backendtrafficpolicy.go#L2535-L2600)).
- Anche qui: una sola `BackendTrafficPolicy` effettiva per target, con conflitto per le successive; contiene anche retry, timeout, circuit breaker e altro ([concetto](https://gateway.envoyproxy.io/docs/concepts/gateway_api_extensions/backend-traffic-policy/), [tipi](https://github.com/envoyproxy/gateway/blob/v1.10.0/api/v1alpha1/backendtrafficpolicy_types.go#L68-L100)).
- Da v1.10 i 429 includono `Retry-After` ([note](https://gateway.envoyproxy.io/news/releases/notes/v1.10.0/)).
- Limiti per Consumatore (fuori ambito): il rate limit gira dopo `api_key_auth` ([ordine filtri](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/xds/translator/httpfilters.go#L119-L146)), quindi un selettore `Distinct` sull'header del client sembra praticabile, anche in `local` **[DEDOTTO, NON VERIFICATO]**. Con più chiavi per Consumatore il contatore sarebbe per chiave, dato che ogni chiave ha un client ID diverso.

### Guasti

- Errore di traduzione della policy (per esempio `global` senza servizio configurato): le rotte interessate rispondono **500** ([L1914-L1920](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/backendtrafficpolicy.go#L1914-L1920), [L2276-L2284](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/backendtrafficpolicy.go#L2276-L2284), [L2614-L2616](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/backendtrafficpolicy.go#L2614-L2616)).
- Servizio di rate limit globale non raggiungibile: **fail open per impostazione predefinita**. `rateLimit.failClosed: true` nella configurazione di EG fa rispondere 500; `timeout` predefinito 20 ms ([tipi](https://github.com/envoyproxy/gateway/blob/v1.10.0/api/v1alpha1/envoygateway_types.go#L737-L754), [ratelimit.go#L160](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/xds/translator/ratelimit.go#L160)). È un'impostazione dell'installazione, non della singola API.

## 4. Autenticazione mancante o rifiutata: aperto o chiuso?

**Dipende dal motivo.** "Policy rifiutata" non significa sempre "rotta chiusa".

| Situazione | Traffico | Stato visibile | Fonte |
|---|---|---|---|
| Nessuna policy (né sulla rotta né ereditata) | **Aperto** | nessuno | Il controller aggiunge sicurezza solo alle rotte coperte da una policy ([codice](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/securitypolicy.go#L1736-L1797)) **[DEDOTTO]** |
| `targetRefs` con nome di rotta inesistente | **Aperto** | **nessuno stato** | [L453-L460](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/securitypolicy.go#L453-L460) |
| `sectionName` di regola inesistente | **Aperto** (salvo policy genitore) | `Accepted=False`, `TargetNotFound` | [validate.go#L1656-L1670](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/validate.go#L1656-L1670) |
| Policy rifiutata dall'API server (regole CEL) | In creazione come "nessuna policy"; in aggiornamento resta la versione precedente | errore sulla scrittura | Comportamento dell'ammissione Kubernetes **[DEDOTTO]** |
| Secret mancante, chiave duplicata, riferimento tra namespace non autorizzato | **Chiuso: 500** | `Accepted=False`, `Invalid` | [L1488-L1557](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/securitypolicy.go#L1488-L1557), [L571-L580](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/securitypolicy.go#L571-L580) |
| Policy in conflitto (perdente) | Vale la vincente: **aperto se la vincente non ha autenticazione** **[DEDOTTO]** | `Accepted=False`, `Conflicted` | [L1202-L1260](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/securitypolicy.go#L1202-L1260) |
| Fusione con la policy genitore fallita (`mergeType`) | Non viene impostato il 500: si ricade sul genitore, o **aperto** **[DEDOTTO]** | `Accepted=False` | [L634-L646](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/securitypolicy.go#L634-L646) |
| Policy più specifica senza autenticazione (rotta o regola), senza `mergeType` | **Aperto**: sostituisce quella ereditata **[DEDOTTO]** | genitore con `Overridden=True` | [concetto](https://gateway.envoyproxy.io/docs/concepts/gateway_api_extensions/security-policy/) |
| Secret senza chiavi utilizzabili | Chiuso (richieste rifiutate) | | [note v1.10.0](https://gateway.envoyproxy.io/news/releases/notes/v1.10.0/) |
| Chiave assente o sconosciuta | 401 | | [task](https://gateway.envoyproxy.io/docs/tasks/security/apikey-auth/) |

**Accettata non significa applicata dal proxy.** Se Envoy rifiuta la configurazione xDS continua a servire l'ultima valida; il fallimento va osservato con le metriche di rifiuto xDS ([matrice](https://gateway.envoyproxy.io/news/releases/matrix/)).

**Rispettare la regola di Varco ("non raggiungibile prima che la protezione sia accettata")** **[DEDOTTO, da provare]**: poiché una policy su una rotta non ancora esistente non riceve stato, non si può aspettare `Accepted` prima di creare la rotta. L'opzione più solida è una `SecurityPolicy` sul `Gateway` con `authorization.defaultAction: Deny`, sostituita su ogni rotta dalla policy della rotta (senza `mergeType`). Le API pubbliche richiedono allora una policy esplicita che consenta. Questa base non protegge dalla riga "policy più specifica senza autenticazione".

## 5. Backend esterni al cluster

| Modo | Risorse | Natura | Note |
|---|---|---|---|
| `Backend` | `Backend.spec.endpoints[].fqdn{hostname,port}` o `ip{address,port}`; `HTTPRoute.backendRefs` con `group: gateway.envoyproxy.io`, `kind: Backend` | Specifico | **Disattivato di default**: `EnvoyGateway.extensionApis.enableBackend: true` ([task](https://gateway.envoyproxy.io/docs/tasks/traffic/backend/)) |
| `Service` senza selettore + `EndpointSlice` `addressType: FQDN` | Risorse Kubernetes | `backendRef` a `Service` standard; la risoluzione FQDN dipende dall'implementazione **[DEDOTTO]** | Nessun flag ([task](https://gateway.envoyproxy.io/docs/tasks/traffic/routing-outside-kubernetes/)) |
| `Service` di tipo `ExternalName` | | | **Non supportato** ([validate.go#L213-L225](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/validate.go#L213-L225)) |

- Rischi dichiarati di `Backend`: accesso al localhost di Envoy (e al suo admin) e, con `DynamicResolver`, a qualsiasi destinazione; si consiglia RBAC restrittivo. Loopback e `localhost` sono vietati ([task](https://gateway.envoyproxy.io/docs/tasks/traffic/backend/), [backend.go#L230-L270](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/backend.go#L230-L270)).
- TLS: `Backend.spec.tls` (`caCertificateRefs` o `wellKnownCACertificates`, `sni`, `autoSNIFromEndpointHostname`, `insecureSkipVerify`) e/o lo standard `BackendTLSPolicy`, che prevale sui campi sovrapposti ([backend_types.go#L194-L272](https://github.com/envoyproxy/gateway/blob/v1.10.0/api/v1alpha1/backend_types.go#L194-L272), [task TLS](https://gateway.envoyproxy.io/docs/tasks/security/backend-tls/)).
- Stato: `Backend.status.conditions` (`Accepted` / `Invalid`), non è un `PolicyStatus` ([L297-L336](https://github.com/envoyproxy/gateway/blob/v1.10.0/api/v1alpha1/backend_types.go#L297-L336)). A flag spento il `Backend` non è accettato ([backend.go#L25-L35](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/backend.go#L25-L35)).

## 6. Lettura dello stato

`SecurityPolicy` e `BackendTrafficPolicy` usano il `PolicyStatus` della Gateway API: `status.ancestors[]` con `ancestorRef`, `controllerName`, `conditions[]` ([tipo](https://github.com/envoyproxy/gateway/blob/v1.10.0/api/v1alpha1/securitypolicy_types.go#L34-L36), [status/policy.go](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/status/policy.go)). Per una policy su rotta, l'`ancestorRef` è il `Gateway` (o `ListenerSet`) genitore, non la rotta ([codice](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/securitypolicy.go#L469-L525)).

| Condizione | Significato | Fonte |
|---|---|---|
| `Accepted=True`, `Accepted` | Policy accettata | [status/policy.go](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/status/policy.go) |
| `Accepted=False`, `Invalid` / `Conflicted` / `TargetNotFound` / `NotMerged` | Rifiutata (`NotMerged` riguarda policy su backend) | stessa fonte e §4 |
| `Overridden=True` | Policy più specifiche la sostituiscono su una parte del target | [shared_types.go#L46-L57](https://github.com/envoyproxy/gateway/blob/v1.10.0/api/v1alpha1/shared_types.go#L46-L57) |
| `Merged=True` | Fusione tra policy: compare sul figlio (nome del genitore) e sul genitore (rotte fuse) | [L59-L65](https://github.com/envoyproxy/gateway/blob/v1.10.0/api/v1alpha1/shared_types.go#L59-L65), [codice](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/securitypolicy.go#L780-L810) |
| `Warning=True` | Accettata con avvisi (es. campi deprecati) | [L72-L78](https://github.com/envoyproxy/gateway/blob/v1.10.0/api/v1alpha1/shared_types.go#L72-L78) |
| `Aggregated=True` | Elenco antenati troncato a 16 | [policy_helpers.go](https://github.com/envoyproxy/gateway/blob/v1.10.0/api/v1alpha1/policy_helpers.go) |

- **Non esiste una condizione `Attached`**: tra le condizioni sopra, nessuna conferma l'aggancio. L'assenza di stato significa "non agganciata" ([§4](#4-autenticazione-mancante-o-rifiutata-aperto-o-chiuso)).
- Controllare sempre `controllerName` e `observedGeneration`. Se lo stato venga cancellato quando il target sparisce è **[NON VERIFICATO]**.
- Una rotta va considerata protetta solo se: esiste la policy attesa, contiene `apiKeyAuth`, ha `Accepted=True` aggiornato per ogni genitore della rotta, e nessuna policy su regola la sostituisce **[DEDOTTO]**.
- `GatewayClass.status.supportedFeatures` **non è pubblicato** da v1.10.0 ([gatewayclass.go#L28-L37](https://github.com/envoyproxy/gateway/blob/v1.10.0/internal/gatewayapi/status/gatewayclass.go#L28-L37)): non si può usare per scoprire le capacità.

## 7. Standard o specifico

| Funzione | Standard Gateway API | Specifico di Envoy Gateway |
|---|---|---|
| Rotte e infrastruttura | `GatewayClass`, `Gateway`, `HTTPRoute`, `GRPCRoute`, `ListenerSet`, `ReferenceGrant`, nel canale standard di [v1.6.1](https://github.com/kubernetes-sigs/gateway-api/tree/v1.6.1/config/crd/standard) | `EnvoyProxy`, configurazione `EnvoyGateway` |
| TLS verso il backend | `BackendTLSPolicy` (canale standard, stessa fonte) | `Backend.spec.tls` |
| Chiavi API e accesso | Nessuna risorsa standard tra i CRD citati. Il filtro `ExternalAuth` di `HTTPRoute` è sperimentale ([tipi](https://github.com/kubernetes-sigs/gateway-api/blob/v1.6.1/apis/v1/httproute_types.go#L1001-L1011)) | `SecurityPolicy` |
| Limite di richieste | Nessuna risorsa nel canale standard; `XBackendTrafficPolicy` è sperimentale ([CRD](https://github.com/kubernetes-sigs/gateway-api/tree/v1.6.1/config/crd/experimental)) | `BackendTrafficPolicy.rateLimit` |
| Backend FQDN/IP | `XBackend` è sperimentale (stessa fonte); supporto in EG v1.10.0 non trovato nel sorgente **[NON VERIFICATO]** | `Backend` |
| Stato | Condizioni di `HTTPRoute`/`Gateway`; forma `PolicyStatus` | Condizioni `Overridden`, `Merged`, `Warning`, `Aggregated`; `Backend.status` |

## 8. Differenze con il modello `AgentgatewayPolicy` e interfaccia dei driver

Confronto con agentgateway `v1.7.0`. Esistono release successive ([v1.8.1](https://github.com/agentgateway/agentgateway/releases/tag/v1.8.1)), non esaminate. La capacità di agentgateway è in [agentgateway.md](agentgateway.md).

| Tema | agentgateway | Envoy Gateway | Effetto sull'interfaccia |
|---|---|---|---|
| Oggetti | Una risorsa con sezioni `frontend`/`traffic`/`backend` ([tipi#L74](https://github.com/agentgateway/agentgateway/blob/v1.7.0/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L74)) | `SecurityPolicy` + `BackendTrafficPolicy` + `Backend` | Il driver riceve lo stato desiderato dell'API intera e restituisce un insieme di oggetti |
| Composizione | Più policy fuse campo per campo ([L96-L145](https://github.com/agentgateway/agentgateway/blob/v1.7.0/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L96-L145)); `strategy.inheritance: Override` ([L150](https://github.com/agentgateway/agentgateway/blob/v1.7.0/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L150)) | Una per target e per tipo; la più specifica sostituisce, salvo `mergeType` | Niente operazioni "aggiungi policy per funzione": un solo scrittore per oggetto, e rilevazione di policy altrui sullo stesso target |
| Hash delle chiavi | `key` o `keyHash` `sha256:` ([L1426](https://github.com/agentgateway/agentgateway/blob/v1.7.0/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L1426)) | Solo testo | Capacità `keyStorage: hashed \| plaintext`. Il dominio non deve assumere di poter rileggere né di poter salvare solo l'hash |
| Dati per chiave | `metadata` JSON, usabile in altre policy; `secretRef`, `secretSelector`, `configMapSelector` (stessa fonte) | Solo client ID; elenco esplicito `credentialRefs` | Il modello Consumatore/Chiave appartiene al nucleo; il driver lo materializza |
| Accesso per API | Può usare autorizzazione CEL sui metadati della chiave (stessa fonte) | Appartenenza ai Secret referenziati (schema A) | Operazione di driver `setAccess(api, consumatori)`, dichiarativa |
| Posizione delle chiavi | Dipende dallo schema scelto | Nello schema A, un Secret per Consumatore condiviso tra le API | Revoca e rotazione sono del driver, non una scrittura generica su Secret |
| Rate limit | `local[]` (`requests` o `tokens`, `Seconds`/`Minutes`/`Hours`, `burst`, `key` CEL) e `global` con `backendRef`/`url`, `domain`, `descriptors`; i valori dei limiti stanno nel servizio esterno ([L3206-L3420](https://github.com/agentgateway/agentgateway/blob/v1.7.0/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L3206-L3420)) | `local.rules` / `global.rules` con i limiti nella policy; Redis | Modello comune minimo: richieste per secondo/minuto/ora, ambito `local`. `global` come capacità a parte |
| Guasto del rate limit globale | `failureMode` per policy, predefinito `FailClosed` ([L3274](https://github.com/agentgateway/agentgateway/blob/v1.7.0/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L3274)) | `failClosed` per installazione, predefinito `false` | Mostrare il comportamento come informazione del driver, non come campo comune |
| Backend esterni | `AgentgatewayBackend.spec.static{host,port}` ([tipi](https://github.com/agentgateway/agentgateway/blob/v1.7.0/controller/api/v1alpha1/agentgateway/agentgateway_backend_types.go#L58)) | `Backend`, dietro flag | Capacità con prerequisito di installazione, verificabile a runtime |
| Stato | Condizioni `Accepted` e `Attached` ([codice](https://github.com/agentgateway/agentgateway/blob/v1.7.0/controller/pkg/agentgateway/plugins/traffic_plugin.go#L340-L385)) | `Accepted`, `Overridden`, `Merged`; nessun `Attached` | Il driver restituisce uno stato normalizzato, mai condizioni grezze |

Comportamento fail open/closed di agentgateway con policy rifiutata: **[NON VERIFICATO]** in questa ricerca. `apiKeyAuthentication.mode` ha anche `Optional` e `Permissive`, che lasciano passare richieste senza chiave valida ([L1411](https://github.com/agentgateway/agentgateway/blob/v1.7.0/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L1411)).

### Proposta di contratto del driver (inferenza progettuale, non da fonti)

1. `capabilities()`: versione, `keyStorage`, rate limit `local`/`global` con unità ammesse, backend esterni (disponibile / da abilitare).
2. `reconcile(api, accessi, chiavi, limite, backend)`: dichiarativo, restituisce gli oggetti da applicare.
3. `status(api)`: per protezione, limite e backend uno tra `pending`, `active`, `rejected`, `partiallyOverridden`, `conflicting`, `absent`, più messaggio originale.
4. `preflight(api)`: segnala policy estranee sullo stesso target o più specifiche.
5. Ordine di pubblicazione sicuro deciso dal driver (per EG: base di diniego sul `Gateway`, §4).

## 9. Da provare sul cluster locale

- Schema A: rotazione, revoca, Secret mancante, Consumatore senza chiavi.
- Schema C, se interessa.
- Finestra tra creazione di rotta e policy, con e senza diniego di base sul `Gateway`.
- Policy in conflitto, nome di target errato, policy su regola.
- Stato residuo dopo la cancellazione di una rotta.
- `local` rate limit con più repliche.
- `Backend` FQDN con TLS e riscrittura dell'host.

## 10. Provato sul cluster

Data: 2026-12-25. k3d (k3s v1.35.5), Gateway API v1.6.1 canale standard, **Envoy Gateway v1.10.1**, una replica del proxy salvo dove detto, 2 repliche del Verificatore. Le prove si ripetono con `IMPLEMENTATION=envoy-gateway dev/cluster/e2e.sh`.

### 10.1 La finestra delle connessioni aperte prima

`SecurityPolicy` accettata, poi la rotta: su connessioni **nuove** mai una risposta senza Chiave. Su connessioni **inattive aperte prima** della prima rotta del listener, una richiesta senza Chiave ha avuto **200** dal backend per tutto lo svuotamento del listener (fino a 20 s nella prova; il predefinito letto nei sorgenti è 60 s).

Causa: i filtri (`ext_authz`, RBAC) arrivano ad Envoy con il listener (LDS), le rotte per conto loro (RDS). La connessione vecchia resta sul listener vecchio, senza il filtro, ma vede le rotte nuove. Nessun ordine di scrittura e nessuno stato la evitano: la policy è `Accepted` e la prova su una connessione nuova dà 401.

Chiusa con due regole nella rotta: quella verso il backend chiede l'header `x-varco-pass` con un valore derivato dall'UID dell'API, che aggiunge solo il Verificatore (`headersToBackend` con `recomputeRoute: true`); l'altra riscrive il percorso e va al Verificatore, che risponde 503. Dopo: nessun 200 senza Chiave su 200 connessioni aperte prima, 140 prima che l'host esistesse e 60 mentre l'API era Pubblica (`TestEnvoyGatewayNeverOpensOnOldConnections`).

### 10.2 Le Chiavi con `extAuth` HTTP

| Provato | Esito |
|---|---|
| `extAuth.http` con `pathOverride`, `headersToBackend`, `recomputeRoute`, `failOpen: false`, `statusOnError: 503` | Funziona |
| Che cosa riceve il Verificatore | Metodo, percorso, `Authorization`, `Content-Length: 0`. Non il corpo né gli altri header |
| Due header `Authorization` | Uniti con una virgola: rifiutati |
| Che cosa riceve il backend | Né la Chiave né `x-varco-pass`, anche se li manda chi chiama |
| Riavvio progressivo del Verificatore | Non visto da 5.952 richieste |
| Una replica del Verificatore uccisa | In una prova 503 per circa 2 s, in un'altra nessun errore su 1.456 richieste |
| Nessuna replica pronta | 500 a tutti; la policy diventa `Accepted=False` con "ExtAuth: no ready endpoints for the related Service"; torna da sola |
| `weight` di un `backendRef` | Il server API scrive `1` se manca: il driver lo dichiara, altrimenti la policy sembra sempre diversa da quella voluta |

### 10.3 Policy

- `SecurityPolicy` con `authorization.defaultAction: Deny` sul `ListenerSet`: accettata anche senza rotte. Una rotta senza una sua policy risponde 403. La policy della rotta la sostituisce per intero.
- Ogni Deploy di un'API Protetta cambia il listener. Le connessioni aperte ricevono `connection: close`, e la loro ultima richiesta può avere un 500 o un 503 anche con una Chiave valida: da 1 a 2 su 6.000-11.000 per cambio di indirizzo, 8 cambi di fila.
- `SecurityPolicy` altrui che lasciano entrare tutti, su rotta, `ListenerSet`, suo listener, Gateway e regola: nessuna richiesta senza Chiave passata (circa 1.200 per caso). Cancellate a forza le policy di Varco, nemmeno: la rotta ha il cancello.
- Una `ClientTrafficPolicy` che scrive una Chiave valida in ogni richiesta (`earlyRequestHeaders`): Varco toglie la rotta, ma in una prova su due 1 richiesta senza Chiave ha avuto 200 prima.

### 10.4 Limite di richieste

`rateLimit.local` conta per replica del proxy. I 401 non consumano il limite. Il 429 ha il corpo `local_rate_limited`.

### 10.5 Backend esterni e certificati

- Un `Backend` **non ha stato finché una rotta non lo usa**. Aspettarlo prima di scrivere la rotta aspetta per sempre.
- Con un certificato **scaduto** Envoy Gateway rifiuta il listener (`ResolvedRefs=False`, `InvalidCertificateRef`) e non fa alcun handshake. agentgateway invece lo serve. Un nome sbagliato o un'autorità sconosciuta li servono entrambi.

### 10.6 Solo letto nei sorgenti, non provato

- Ordine dei filtri: CORS, modifica degli header, `ext_authz`, RBAC, limite di richieste. `EnvoyProxy.spec.filterOrder` può cambiarlo, e Varco non lo legge.
- A parità di bersaglio vince la policy più vecchia, l'altra è `Conflicted`. `mergeType` fonde con il genitore invece di sostituirlo.
- Una `EnvoyPatchPolicy` può riscrivere tutto: il driver la tratta sempre da conflitto.
