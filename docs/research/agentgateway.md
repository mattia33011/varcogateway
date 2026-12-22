# agentgateway in modalità Kubernetes: cosa serve al primo driver

Ricerca sulle capacità di agentgateway. Fonti consultate il 2026-12-04: documentazione ufficiale, sorgenti ai tag `v1.7.0` e `v1.8.1` (ultima release, [1.8.1 del 2026-12-01](https://github.com/agentgateway/agentgateway/releases/tag/v1.8.1)), note di rilascio. Nulla è stato provato su un cluster.

Legenda:

- senza etichetta: scritto nella fonte citata;
- **[dedotto]**: ricavato leggendo il codice, da confermare con una prova;
- **[non verificato]**: non trovato o non controllato.

I numeri di riga si riferiscono a `v1.8.1`.

## Sintesi

- Tutte le capacità richieste esistono già in 1.7.0. Le risorse sono `AgentgatewayPolicy` e `AgentgatewayBackend` (gruppo `agentgateway.dev/v1alpha1`).
- **Il comportamento di base è fail open**: una rotta senza policy di autenticazione effettiva inoltra il traffico. Una protezione di riserva a livello di Gateway lo rende fail closed (§7).
- `Accepted=True` non basta: va letto anche il `reason` (`PartiallyValid`), `Attached` e `observedGeneration`. Nemmeno tutto verde prova che il proxy stia applicando la policy.
- Conviene puntare a **1.8.x**: corregge un aggiramento delle policy di rotta presente fino a 1.7.0 e un ripiego in chiaro del TLS verso i backend (§8).

## 1. GatewayClass

- `controllerName`: `agentgateway.dev/agentgateway` ([controller.go](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/wellknown/controller.go#L9)).
- Nome predefinito della GatewayClass: `agentgateway` ([controller.go](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/wellknown/controller.go#L5)), creata dall'installazione ([installazione Helm](https://agentgateway.dev/docs/kubernetes/latest/documentation/install/helm/)).
- Il `controllerName` è configurabile con il valore Helm `controllerName` ([values.yaml](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/install/helm/agentgateway/values.yaml#L257-L260)). Il driver va quindi associato alla GatewayClass per configurazione, come già previsto da R2.

## 2. Chiavi API

Campo: `AgentgatewayPolicy.spec.traffic.apiKeyAuthentication` ([tipi 1.8.1](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L1505-L1635), [riferimento API](https://agentgateway.dev/docs/kubernetes/latest/reference/api-kubespec/policies/)).

| Campo | Significato |
|---|---|
| `mode` | `Strict` (predefinito), `Optional` (senza chiave passa), `Permissive` (non rifiuta mai) |
| `secretRef` | un solo Secret |
| `secretSelector.matchLabels` | più Secret |
| `configMapSelector.matchLabels` | più ConfigMap, solo hash |
| `location` | dove leggere la chiave: header, query, cookie, espressione. Predefinito `Authorization: Bearer` |

Va impostata **esattamente una** tra `secretRef`, `secretSelector`, `configMapSelector` ([tipi](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L1521)).

### Formato delle voci

Ogni voce di `data` è una chiave. Il nome della voce è un identificatore libero. Il valore è la chiave in chiaro (solo Secret) oppure un JSON con `key` **o** `keyHash`, più `metadata` facoltativo ([tipi](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L1530-L1632)).

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: key-7f3a
  namespace: apim
  labels:
    example.dev/api-orders: "true"
data:
  key-7f3a: |
    {"keyHash": "sha256:<64 cifre esadecimali>", "metadata": {"consumer": "billing"}}
```

### Solo hash

- Formato `sha256:<hex>`, 32 byte; il controller lo valida ([traffic_plugin.go](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/plugins/traffic_plugin.go#L1006-L1019)).
- Le ConfigMap accettano **solo** `keyHash`; una `key` in chiaro viene scartata. La documentazione raccomanda ConfigMap con hash ([guida API key](https://agentgateway.dev/docs/kubernetes/latest/documentation/security/extauth/apikey/)).
- L'hash si calcola sui byte esatti della chiave, senza a capo finale. Il client invia la chiave in chiaro ([guida](https://agentgateway.dev/docs/kubernetes/latest/documentation/security/extauth/apikey/)).
- È SHA-256 semplice, senza sale ([apikey.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/http/apikey.rs)). **[dedotto]** Le chiavi devono essere generate con alta entropia, e il permesso di scrivere quelle ConfigMap equivale a poter creare chiavi valide.
- Disponibile da **1.4.0** ([note 1.4.0](https://github.com/agentgateway/agentgateway/releases/tag/v1.4.0)); presente in 1.7.0 ([tipi 1.7.0](https://github.com/agentgateway/agentgateway/blob/v1.7.0/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L1411-L1537)). La [guida 1.7.x](https://agentgateway.dev/docs/kubernetes/1.7.x/documentation/security/apikey/) non cita `keyHash`, il CRD sì.

### Più chiavi per Consumatore

- Non esiste una risorsa "Consumatore". Più voci, o più Secret/ConfigMap selezionati per etichetta, con lo stesso `metadata` (es. `consumer`) ([tipi](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L1530-L1632)).
- I campi di `metadata` sono leggibili in CEL come `apiKey.<campo>` ([guida](https://agentgateway.dev/docs/kubernetes/latest/documentation/security/extauth/apikey/), [apikey.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/http/apikey.rs)).
- Se la stessa chiave compare in più sorgenti il comportamento è **non definito** ([tipi](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L1546-L1551)).
- I selettori cercano solo nel namespace della policy ([traffic_plugin.go](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/plugins/traffic_plugin.go#L1021-L1076)).

## 3. Accesso API per API

La policy punta a una `HTTPRoute` con `targetRefs` (o a una singola regola con `sectionName`). Policy e destinazione devono stare nello stesso namespace; una policy ammette un solo kind di destinazione, fino a 16 riferimenti ([targeting](https://agentgateway.dev/docs/kubernetes/latest/documentation/about/policies/target-merge/), [tipi](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L74-L100)).

Due modi di concedere l'Accesso:

| Modo | Come | Effetto |
|---|---|---|
| A. Insieme di chiavi per rotta | Ogni rotta ha `apiKeyAuthentication` con un selettore su un'etichetta propria dell'API; concedere = aggiungere l'etichetta | Chiave non autorizzata: 401. **[dedotto]** Se il selettore non trova nulla: tutto rifiutato |
| B. Chiavi comuni più autorizzazione | `apiKeyAuthentication` largo, più `traffic.authorization` sulla rotta con `action: Require` e `policy.matchExpressions` su `apiKey.<campo>` | Non autorizzato: 403 |

Fonti: [guida API key](https://agentgateway.dev/docs/kubernetes/latest/documentation/security/extauth/apikey/), [guida autorizzazione](https://agentgateway.dev/docs/kubernetes/latest/documentation/security/authorization/).

Regole di unione che condizionano il modello:

- La fusione è per campo: la policy più specifica (`Gateway < Listener < Route < Route rule`) sostituisce l'intero campo, quindi `apiKeyAuthentication` sulla rotta **rimpiazza** quello del Gateway, insieme di chiavi compreso ([unione](https://agentgateway.dev/docs/kubernetes/latest/documentation/about/policies/target-merge/#merging)).
- `authorization` invece si **somma** tra i livelli: `Deny`, poi `Require`, poi `Allow` ([autorizzazione](https://agentgateway.dev/docs/kubernetes/latest/documentation/security/authorization/), [binds.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/store/binds.rs#L1097-L1102)). **[dedotto]** Un `Allow` sul Gateway allarga gli `Allow` di rotta: per il modo B usare `Require`.
- A parità di specificità e campo vince la policy **più vecchia**, e tutte restano `Accepted`/`Attached=True` senza alcun segnale ([parità](https://agentgateway.dev/docs/kubernetes/latest/documentation/about/policies/target-merge/#ties)). Il driver deve garantire una sola policy per campo e destinazione, anche rispetto a policy non create da Varco.
- `strategy.inheritance: Override` su un livello alto impedisce alle rotte di sostituirne i campi ([strategie](https://agentgateway.dev/docs/kubernetes/latest/documentation/about/policies/target-merge/#strategy)).

## 4. Limite di richieste per API

Campo: `spec.traffic.rateLimit`, con `local` e/o `global` ([tipi](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L3430-L3516)).

### Locale: nessun servizio esterno

```yaml
spec:
  targetRefs:
  - {group: gateway.networking.k8s.io, kind: HTTPRoute, name: orders}
  traffic:
    rateLimit:
      local:
      - requests: 100
        unit: Minutes   # Seconds | Minutes | Hours
        burst: 20
```

- Gira nel proxy; superato il limite risponde 429 ([limite locale](https://agentgateway.dev/docs/kubernetes/latest/documentation/security/rate-limit/local/)).
- Il contatore è **per replica**: il limite effettivo è circa limite × repliche ([guida 1.7.x](https://agentgateway.dev/docs/kubernetes/1.7.x/documentation/security/rate-limit-http/), [tipi](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L3582-L3585)).
- `local[].key` (CEL, es. `apiKey.consumer`) crea un contatore per valore, con numero di contatori limitato per replica ([tipi](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L3614-L3621)). Da **1.6.0** ([note 1.6.0](https://github.com/agentgateway/agentgateway/releases/tag/v1.6.0)).
- Il limite di rotta sostituisce quello del Gateway ([ereditarietà](https://agentgateway.dev/docs/kubernetes/latest/documentation/security/rate-limit/local/)). La stessa pagina definisce il limite di Gateway un "tetto" sul totale: per le rotte con limite proprio il codice indica sostituzione, non somma ([binds.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/store/binds.rs#L998-L1065)) **[dedotto]**.
- L'ordine è autenticazione, autorizzazione, poi limite ([httpproxy.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/httpproxy.rs#L251-L337)). **[dedotto]** Le richieste rifiutate con 401/403 non consumano il limite.
- **[provato]** su k3d con 1.8.1 (`cmd/varco/agentgateway_ratelimit_cluster_test.go`): con `requests: N` e senza `burst` passano N richieste e le successive hanno 429, corpo `rate limit exceeded` (testo semplice, con `retry-after`); una richiesta senza Chiave o con Chiave errata riceve 401 anche a contatore esaurito e non lo consuma; una policy di sola `rateLimit` accanto a quella di `apiKeyAuthentication`, sulla stessa rotta, vale insieme (i campi si fondono). Varco la scrive come policy a parte, `<rotta>-limit`.

### Globale: serve un servizio esterno

- Richiede un servizio che parli il protocollo rate limit di Envoy, di norma con Redis; campi `backendRef` (o `url`), `domain`, `descriptors`; i valori dei limiti stanno nel servizio ([limite globale](https://agentgateway.dev/docs/kubernetes/latest/documentation/security/rate-limit/global/)).
- `failureMode`: `FailClosed` predefinito, `FailOpen` facoltativo ([tipi](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L3490-L3516)).

Per R15 basta il limite locale.

## 5. Backend esterni al cluster

```yaml
apiVersion: agentgateway.dev/v1alpha1
kind: AgentgatewayBackend
metadata: {name: ext, namespace: apim}
spec:
  static: {host: api.example.org, port: 443}
---
apiVersion: gateway.networking.k8s.io/v1
kind: BackendTLSPolicy
metadata: {name: ext-tls, namespace: apim}
spec:
  targetRefs:
  - {group: agentgateway.dev, kind: AgentgatewayBackend, name: ext}
  validation: {hostname: api.example.org, wellKnownCACertificates: System}
```

La rotta lo richiama con `backendRefs: [{group: agentgateway.dev, kind: AgentgatewayBackend, name: ext}]` ([esempio ufficiale servizio esterno](https://agentgateway.dev/docs/kubernetes/latest/documentation/security/backendtls/#external-service), [versione 1.7.x](https://agentgateway.dev/docs/kubernetes/1.7.x/documentation/security/backendtls/)).

- `static` richiede `host` e `port` (oppure `unixPath`); `spec` ammette un solo tipo di backend ([tipi backend](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_backend_types.go#L55-L133), [riferimento](https://agentgateway.dev/docs/kubernetes/latest/reference/api-kubespec/backends/)). Presente da 1.0.0 ([tipi 1.0.0](https://github.com/agentgateway/agentgateway/blob/v1.0.0/controller/api/v1alpha1/agentgateway/agentgateway_backend_types.go)).
- In alternativa a `BackendTLSPolicy`: TLS in `spec.policies.tls` del backend o in `AgentgatewayPolicy.spec.backend.tls` ([TLS backend](https://agentgateway.dev/docs/kubernetes/latest/documentation/security/backendtls/)).
- Host header: l'esempio usa il filtro `URLRewrite.hostname`. Il CRD dice che `hostRewrite.mode` è `Auto` in modo predefinito per i backend con nome host ([tipi](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L3640-L3652)).
- Il controllo dei `ReferenceGrant` per i riferimenti **dentro le policy** di un backend dipende da `AGW_BACKEND_REF_GRANT_MODE` (predefinito `route`, che non li controlla) ([debug](https://agentgateway.dev/docs/kubernetes/latest/documentation/operations/debug/)).
- Provato su k3d con 1.8.1: `AgentgatewayBackend` con `static` e `policies.tls: {}`; la rotta lo richiama con `group/kind/name` senza porta né namespace. L'host riceve come `Host` il proprio nome (nessuna riscrittura necessaria, è `Auto`). TLS acceso verso un host in chiaro dà 503 `upstream connection failed`, un nome che non risolve 503 `dns resolution failed`; il backend risulta comunque `Accepted`, quindi lo stato non dice se l'host risponde. TLS verso un host HTTPS reale: 200 (a mano).
- `Service` di tipo `ExternalName` come `backendRef`: **[non verificato]**.

## 6. Leggere lo stato

### AgentgatewayPolicy

Lo stato è un `PolicyStatus` standard: `status.ancestors[]` con `ancestorRef`, `controllerName`, `conditions` ([tipi](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L19-L47)). L'antenato è il **Gateway** (uno per Gateway raggiunto), anche se la policy punta a una rotta ([traffic_plugin.go](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/plugins/traffic_plugin.go#L386-L412)).

| Condizione | `status` / `reason` | Significato |
|---|---|---|
| `Accepted` | True / `Valid` | tradotta senza errori |
| `Accepted` | True / `PartiallyValid` | errori, ma qualcosa è stato inviato al proxy |
| `Accepted` | False / `Invalid` | nulla inviato al proxy; `Attached=False` / `Pending` |
| `Attached` | True / `Attached` | destinazioni risolte |
| `Attached` | False / `Pending` | destinazione mancante, rotta senza Gateway, Gateway di altro controller, policy invalida |

Fonte: [`PolicyConditionMap`](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/plugins/traffic_plugin.go#L336-L384), identica in 1.7.0 ([sorgente](https://github.com/agentgateway/agentgateway/blob/v1.7.0/controller/pkg/agentgateway/plugins/traffic_plugin.go#L335)).

Trappole:

- Con `PartiallyValid` il codice **non scrive `Attached`** ([codice](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/plugins/traffic_plugin.go#L336-L347), [caso di test](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/plugins/testdata/trafficpolicy/authorization-invalid-cel.yaml)). **[dedotto]** Su una policy già valida può restare un vecchio `Attached=True` con `observedGeneration` precedente ([status.go](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/plugins/status.go#L127-L175)).
- Gli errori di aggancio compaiono in un antenato fittizio di nome `StatusSummary` ([codice](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/plugins/traffic_plugin.go#L312-L322)). Se nessun Gateway è risolto, è l'unica voce.
- La colonna `Accepted` di `kubectl get` mostra `True` anche per `PartiallyValid` ([debug](https://agentgateway.dev/docs/kubernetes/latest/documentation/operations/debug/), [1.7.x](https://agentgateway.dev/docs/kubernetes/1.7.x/documentation/operations/debug/)).
- Una policy `backend` su un ListenerSet risulta `Attached` ma non ha effetto ([targeting](https://agentgateway.dev/docs/kubernetes/latest/documentation/about/policies/target-merge/#merging-precedence)).
- **[dedotto]** Modificare un Secret o una ConfigMap non cambia la `generation` della policy: lo stato non conferma che una chiave aggiunta o revocata sia già nel proxy.

Criterio proposto per "protezione accettata" **[dedotto]**: per ogni Gateway genitore della rotta, nella voce con il proprio `controllerName`: `Accepted=True` con `reason=Valid`, `Attached=True`, `observedGeneration == metadata.generation` su entrambe, e nessuna voce `StatusSummary`.

### Altre risorse

- `Gateway`: `Accepted`, `Programmed`; `HTTPRoute`: `Accepted`, `ResolvedRefs` ([debug](https://agentgateway.dev/docs/kubernetes/latest/documentation/operations/debug/)). **[dedotto]** Nessuna delle due dice qualcosa sulle policy.
- `AgentgatewayBackend`: `status.conditions` `Accepted` con reason `Accepted`, `PartiallyValid` o (False) `TranslationError` ([backend_plugin.go](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/syncer/backend/backend_plugin.go#L243-L275)).
- Rifiuti e avvisi del proxy arrivano come **Event** sul `Gateway`: `AgentGatewayNackError`, `AgentGatewayConfigWarning` ([publisher.go](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/syncer/nack/publisher.go#L21-L26)). **[dedotto]** Non risalgono allo stato della policy.

### "Accettata" non è "applicata"

Lo stato nasce dalla traduzione nel controller ([codice](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/plugins/traffic_plugin.go#L189-L334)); **[dedotto]** non contiene una conferma del data plane. Per verificare l'applicazione: richiesta senza chiave che deve dare 401, oppure `agctl proxy trace` e l'ispezione della configurazione caricata ([debug](https://agentgateway.dev/docs/kubernetes/latest/documentation/operations/debug/)).

## 7. Cosa succede al traffico

| Situazione (rotta esistente) | Esito | Base |
|---|---|---|
| Nessuna policy di autenticazione, a nessun livello | **Aperto** | **[dedotto]**: il proxy applica solo le policy presenti ([httpproxy.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/httpproxy.rs#L251-L300)) |
| Policy con `Accepted=False` | **Aperto**, salvo policy di livello superiore | **[dedotto]**: nessuna configurazione prodotta ([codice](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/plugins/traffic_plugin.go#L346-L359)) |
| `targetRef` errato (`Attached=False`) | **Aperto** | **[dedotto]** ([codice](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/plugins/traffic_plugin.go#L230-L322)) |
| `mode: Optional` / `Permissive` | Aperto per scelta (`Optional` rifiuta solo le chiavi errate) | [guida](https://agentgateway.dev/docs/kubernetes/latest/documentation/security/extauth/apikey/) |
| `PartiallyValid`: una voce chiave errata | La voce è scartata, le altre funzionano (chiuso per quella) | [guida](https://agentgateway.dev/docs/kubernetes/latest/documentation/security/extauth/apikey/), [codice](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/plugins/traffic_plugin.go#L1078-L1146) |
| `secretRef` verso un Secret mancante | Chiuso: `Strict` con zero chiavi | **[dedotto]** dallo stesso [codice](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/plugins/traffic_plugin.go#L1050-L1146) |
| Selettore senza corrispondenze | Chiuso (tutto 401); probabilmente senza errore nello stato | **[dedotto]**, stesso codice |
| CEL non valido in `Allow` / `Require` | Chiuso: l'espressione fallisce sempre | [agent_xds.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/types/agent_xds.rs#L239-L253), [authorization.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/http/authorization.rs#L254-L272) |
| CEL non valido in solo `Deny` | **Aperto** | **[dedotto]** dagli stessi file |
| Limite globale con servizio assente | Chiuso se `failureMode` predefinito | [tipi](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L3490-L3501); **[dedotto]** anche per riferimento mancante |
| TLS di backend non costruibile, **1.7.0** | Se nessuna versione precedente era valida, richieste **in chiaro**; un aggiornamento errato lascia la versione precedente | [PR 4198](https://github.com/agentgateway/agentgateway/pull/4198) |
| TLS di backend non costruibile, **da 1.8.0** | Chiuso: 503 | [PR 4198](https://github.com/agentgateway/agentgateway/pull/4198), [note 1.8.0](https://github.com/agentgateway/agentgateway/releases/tag/v1.8.0) |

`PartiallyValid` non significa quindi né "aperto" né "chiuso": dipende dal campo fallito. Per Varco va trattato come errore.

### Conseguenze per la pubblicazione protetta (ticket 06)

- **[dedotto]** Una policy non può risultare `Attached=True` prima che la rotta esista e sia legata a un Gateway ([codice](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/plugins/traffic_plugin.go#L386-L398)). "Prima la policy, poi la rotta" da solo non soddisfa la regola di sicurezza.
- **[non verificato]** Che rotta e policy create insieme arrivino al proxy in modo atomico.
- **Proposta [dedotto], da provare:** una policy di riserva sul `Gateway` con `apiKeyAuthentication`, `mode: Strict` e un selettore che non trova nulla (tutto 401). Ogni API protetta la sostituisce con la propria policy di rotta; se questa manca o è invalida resta il rifiuto. Le API pubbliche richiedono una sostituzione esplicita (`Permissive`). La riserva va tenuta nella fase predefinita `PostRouting`, perché le fasi non si fondono tra loro ([tipi](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L1051-L1070)), e senza `Override`. Con il modo B del §3 una rotta senza la sua `authorization` resterebbe invece accessibile a tutte le chiavi valide.

## 8. Versioni

| Capacità | Disponibile da | 1.7.0 | 1.8.1 |
|---|---|---|---|
| `apiKeyAuthentication` con `secretRef` / `secretSelector` | almeno 1.0.0 ([tipi](https://github.com/agentgateway/agentgateway/blob/v1.0.0/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go)) | sì | sì |
| `keyHash`, `configMapSelector` | 1.4.0 ([note](https://github.com/agentgateway/agentgateway/releases/tag/v1.4.0)) | sì | sì |
| `rateLimit.local` / `global` | almeno 1.0.0 ([tipi](https://github.com/agentgateway/agentgateway/blob/v1.0.0/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go)) | sì | sì |
| `rateLimit.local[].key` | 1.6.0 ([note](https://github.com/agentgateway/agentgateway/releases/tag/v1.6.0)) | sì | sì |
| `strategy.inheritance` | presente al tag [1.3.0](https://github.com/agentgateway/agentgateway/blob/v1.3.0/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go), assente in [1.2.0](https://github.com/agentgateway/agentgateway/blob/v1.2.0/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go) | sì | sì |
| `authorization.action: Require` | almeno 1.4.0 ([rbac.go](https://github.com/agentgateway/agentgateway/blob/v1.4.0/controller/api/v1alpha1/agentgateway/rbac.go)); prima **[non verificato]** | sì ([rbac.go](https://github.com/agentgateway/agentgateway/blob/v1.7.0/controller/api/v1alpha1/agentgateway/rbac.go#L55)) | sì |
| `AgentgatewayBackend.static` | almeno 1.0.0 | sì | sì |
| TLS di backend fail closed | 1.8.0 ([note](https://github.com/agentgateway/agentgateway/releases/tag/v1.8.0)) | **no** | sì |
| Introduzione di `PartiallyValid` | **[non verificato]** | presente | presente |

Correzioni di sicurezza assenti in 1.7.0:

- richieste `Upgrade: h2c` potevano scavalcare le policy di rotta, con backend non conformi; vulnerabile fino a 1.7.0, corretto in 1.8.0 ([GHSA-865q-jmwq-g7g3](https://github.com/agentgateway/agentgateway/security/advisories/GHSA-865q-jmwq-g7g3));
- in modalità `route-and-policy`, le policy inline di `AgentgatewayBackend` non richiedevano `ReferenceGrant` ([GHSA-cmpv-28qp-fqjm](https://github.com/agentgateway/agentgateway/security/advisories/GHSA-cmpv-28qp-fqjm));
- elenco completo nelle [note 1.8.0](https://github.com/agentgateway/agentgateway/releases/tag/v1.8.0), che contengono anche modifiche incompatibili.

### Gateway API e Kubernetes

| agentgateway | Gateway API | Kubernetes |
|---|---|---|
| 1.7.x | 1.4 – 1.6 | 1.32 – 1.37 |
| 1.8.x | **1.5** – 1.7 | 1.32 – 1.37 |

Fonte: [versioni supportate](https://agentgateway.dev/docs/kubernetes/latest/release-notes/versions/). Nota: il [go.mod di 1.7.0](https://github.com/agentgateway/agentgateway/blob/v1.7.0/go.mod#L65) compila contro Gateway API `v1.7.0-rc.3`, oltre l'intervallo dichiarato.

- Canale **standard** sufficiente per questa ricerca: `BackendTLSPolicy` è standard da 1.4, `ListenerSet` da 1.5 (prima richiede il canale sperimentale) ([funzioni sperimentali](https://agentgateway.dev/docs/kubernetes/latest/release-notes/versions/#experimental-features)).
- Minimo consigliato per Varco **[dedotto]**: Gateway API **1.5 standard**, valido sia per 1.7.x sia per 1.8.x e con `ListenerSet` standard.

## 9. Da provare sul cluster locale

1. Policy di riserva sul Gateway: selettore vuoto, sostituzione per rotta, comportamento con policy di rotta invalida o cancellata.
2. Finestra tra creazione della rotta e applicazione della policy.
3. Tempo di propagazione di aggiunta e revoca di una chiave.
4. `secretRef` mancante e selettore vuoto: stato riportato e risposta HTTP.
5. `Attached` e `observedGeneration` quando una policy passa da `Valid` a `PartiallyValid`.
6. Autorizzazione `Require` su `apiKey.<campo>`, anche con metadati a lista (**[non verificato]**).
7. Limite locale con più repliche.
8. Backend esterno HTTPS: Host header e SNI.

## 10. Policy di altri, provate sul cluster (2026-12-11)

Prova: `cmd/varco/agentgateway_foreign_cluster_test.go`, agentgateway 1.8.1 su k3d. Accanto a una rotta scritta dal driver come lo fa Varco (policy `Strict`, Chiavi, riserva sul `ListenerSet`) si crea una policy di altri e si mandano richieste ogni 5 ms, senza Chiave e con una Chiave valida, a ogni regola di due rotte: `lab1` ha due regole (una con nome) e `lab2` una sola, senza nome, come quelle di Varco. Nessun controller di Varco interviene, quindi si vede solo quello che fa il Gateway. 74 casi, circa 1.800 richieste ciascuno (1,5 s di osservazione, più 0,3 s prima), e per ognuno si chiede anche la regola del driver. Il test fallisce se i due non concordano.

| Policy di altri | Rotta senza Chiave | Regola ora |
|---|---|---|
| `Override` sul Gateway con `apiKeyAuthentication: Permissive` | **apre** | conflitto |
| come sopra, con `sectionName` uguale al nome del listener del `ListenerSet` (`other`, o `http` per le rotte di Varco) | apre | conflitto |
| come sopra, con `sectionName: http` (il listener del Gateway) e il `ListenerSet` con un altro nome | **non apre**: il nome si confronta con quello del listener del `ListenerSet`, non con i listener del Gateway | non conflitto |
| come sopra, con un `sectionName` che nessun listener ha | non apre | non conflitto |
| `targetSelectors` di Gateway con etichette che corrispondono | apre | conflitto |
| `targetSelectors` di Gateway con etichette che non corrispondono | non apre | **conflitto, per scelta**: Varco non vede le etichette del Gateway né le loro modifiche |
| `Override` su `ListenerSet`, o sul suo listener | apre; con un listener che non c'è, no | conflitto solo se il listener è `http` |
| `Permissive` su `ListenerSet`, senza `Override` | non apre se la rotta ha la propria policy (la più specifica sostituisce); **apre** nell'istante in cui c'è la riserva e non ancora la policy della rotta, se la policy di altri è più vecchia | conflitto |
| `Permissive` sulla rotta, più nuova di quella di Varco | non apre (perde il pareggio, anche se ha altri campi) | non conflitto |
| `Permissive` sulla rotta, più vecchia | apre (40 richieste su 40) | conflitto |
| `Permissive` su una regola (`sectionName`) | apre **solo quella regola**, se ha quel nome; con nomi che una regola senza nome potrebbe avere implicitamente (`0`, `1`, `rule0`, `rule1`, `rule-0`) non apre | non conflitto: Varco non dà nome alle regole |
| `Strict` senza Chiavi su una regola | non apre; rifiuta anche le Chiavi valide su quella regola | non conflitto |
| `basicAuthentication` (`Strict`, `Optional`), `jwtAuthentication` (`Strict`, `Optional`, `Permissive`), `extAuth` (`FailOpen`, `FailClosed`), su rotta, regola, `ListenerSet` e Gateway con `Override` | **non apre mai**. `Strict` e `jwt` rifiutano anche le Chiavi valide (401), `extAuth` `FailClosed` dà 403; `Optional`, `Permissive`, `FailOpen` non cambiano nulla | non conflitto |
| `directResponse` su rotta, regola, `ListenerSet`, Gateway con `Override` | non apre (401 senza Chiave) | non conflitto (prima: conflitto) |
| `authorization` `Allow` `true`, `cors`, `headerModifiers`, `timeouts`, `transformation` con `authorization` impostata alla Chiave, `extProc` che non risponde, su rotta o Gateway con `Override` | non aprono | non conflitto |
| `phase: PreRouting` con `apiKeyAuthentication`, `basicAuthentication`, `jwtAuthentication`, `authorization` o `cors`, anche con `Override` | non apre | non conflitto (prima, con `Override`: conflitto) |
| `phase: PreRouting` con `transformation` che imposta `Authorization` alla Chiave, su Gateway o `ListenerSet`, con o senza `Override` | **apre** | conflitto |
| `phase: PreRouting` con `extProc` o `extAuth` (server irraggiungibile, `FailOpen`) | non apre (non modifica nulla) | conflitto, per scelta: un processore che funziona potrebbe riscrivere la richiesta; **non provato** |

Limiti delle prove: la trasformazione scrive una Chiave valida, perché Varco non dà un modo di conoscerne una che non si possieda; chi la scrive la conosce. `extProc` ed `extAuth` sono stati provati verso un servizio che non esiste. Non si è provato con più repliche del proxy, con HTTPS, né con un Gateway che ha più `ListenerSet` con lo stesso nome di listener (tutti quelli di Varco si chiamano `http`: un `sectionName: http` sul Gateway li raggiunge tutti).

### Un backend che risponde 401 da sé

Con una policy di altri che apre la rotta e un backend che risponde 401 (`traefik/whoami`, `POST /health` con corpo `401`), una richiesta senza Chiave riceve 401 anche dal backend, e la prova che guarda solo il codice la prende per un rifiuto (`Refused`): provato. Il 401 di agentgateway 1.8.1 ha corpo `authentication failed`, tipo `text/plain`, per una richiesta senza Chiave e per una sbagliata; quello del backend di prova ha il corpo vuoto. Il driver dichiara il corpo (`Capabilities.RefusalBody`) e la prova considera un rifiuto solo un 401 con quel corpo: un altro è `Unexpected` con `ForeignRefusal`, la rotta viene tolta (`probeFailed`) e il messaggio lo dice. Limite: un backend che risponde esattamente `authentication failed` non si distingue, e un'altra versione del Gateway con un altro testo fa togliere le rotte finché il driver non è aggiornato (la prova del cluster controlla il testo).
