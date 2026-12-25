# Limite di richieste condiviso tra le repliche

Quale servizio e quale archivio possono contare un limite unico per API. Data: 2026-12-25. Ticket: [#66](https://github.com/mattia33011/varcogateway/issues/66); la decisione è in [#72](https://github.com/mattia33011/varcogateway/issues/72).

**Metodo.** Solo fonti primarie, alle versioni agentgateway `v1.8.1`, Envoy Gateway `v1.10.1` (Envoy `v1.40.2`), Valkey `9.2.2`, Redis `8.12.2`, Dragonfly `v2.2.1`. `envoyproxy/ratelimit` non ha versioni dopo la 1.4.0 del 2020: pubblica un'immagine per commit ([README](https://github.com/envoyproxy/ratelimit/blob/f69b44cd18133df11624d453f0020ee1f4b5a3e3/README.md#docker-image)). Qui è letto al commit `f69b44c` (2026-12-24); Envoy Gateway 1.10.1 installa `a7a61514` (2026-11-21), 16 commit prima.

**Niente è stato provato su un cluster.** Ogni fatto è segnato: **[doc]** documentato, **[codice]** letto nei sorgenti, **[dedotto]** ricavato e non verificato.

Abbreviazioni nei link: `AGW`, `EG`, `RL`, `ENVOY` sono i sorgenti alle versioni sopra.

## 1. Risposte

**Stesso protocollo?** Sì: `envoy.service.ratelimit.v3.RateLimitService/ShouldRateLimit`, gRPC, per entrambi **[codice]**.

**Si può puntare a un servizio di Varco, dal namespace di Varco?**

- **agentgateway: sì.** `rateLimit.global.backendRef` nella `AgentgatewayPolicy` della rotta. Può anche mandare il limite dentro la richiesta (`limitOverride`): il servizio non deve conoscere le API **[doc]**.
- **Envoy Gateway: no.** `BackendTrafficPolicy.rateLimit.global` contiene solo regole. L'indirizzo è fisso nel codice: `envoy-ratelimit`, nel namespace di Envoy Gateway **[codice]**.

**Che cosa sta nella configurazione globale di Envoy Gateway?** Tutto tranne le regole: accensione, indirizzo di Redis, TLS, `timeout`, `failClosed`, repliche e immagine del servizio. È dell'Operatore. Se non è acceso, una policy con `global` è un errore e le rotte interessate rispondono 500 **[codice]**.

**Un solo `envoyproxy/ratelimit` per i due driver?** Non quello di Envoy Gateway: dalla 1.10.1 pretende un certificato client di Envoy Gateway **[doc]**. Uno installato accanto a Varco serve solo agentgateway.

**Contare nel Verificatore è un'alternativa vera?** Sì, leggendo il codice. Un 429 del Verificatore arriva a chi chiama con stato, header e corpo **[codice]**. Vale anche per le API Pubbliche: oggi il driver non mette `extAuth` sulla loro `SecurityPolicy`, ma può metterlo **[dedotto]**.

**Servizio o archivio fermi?**

| | Predefinito | Si può cambiare | Attesa predefinita |
|---|---|---|---|
| agentgateway, `global` | chiuso, 500 | per policy (`failureMode`) | **10 s**, per proxy |
| Envoy Gateway, `global` | aperto | solo per tutta l'installazione | 20 ms |
| Envoy Gateway, `extAuth` | chiuso; Varco imposta 503 | per policy (`failOpen`) | 10 s; Varco imposta 3 s |

**Il limite per replica può restare come rete?** Sì con entrambi: `local` e `global` stanno insieme nella stessa policy **[codice]**, e `local` si può affiancare a `extAuth` **[dedotto]**. Con il conteggio condiviso fermo e aperto, il massimo torna `limite × repliche`, come oggi.

**Archivio?** Valkey, Redis e Dragonfly hanno tutti i comandi necessari, TLS e password. Cambiano licenza e memoria. **Dragonfly non è più sotto BSL dalla 2.1.**

**Latenza?** Nessuna misura pubblicata trovata per una richiesta con limite globale, né da agentgateway, né da Envoy Gateway, né da `ratelimit`. Va misurata (sezione 6).

## 2. Confronto dei servizi

| | A. `envoyproxy/ratelimit` accanto a Varco | B. `global` di Envoy Gateway | C. Verificatore di Varco |
|---|---|---|---|
| agentgateway | sì | no | sì, con gRPC (C1) o `extAuth` HTTP (C2) |
| Envoy Gateway | **no** | sì, se l'Operatore lo accende | sì, con l'`extAuth` che c'è già |
| Chi configura Redis | Varco | l'Operatore, nel namespace di Envoy Gateway | Varco, una volta sola |
| Che cosa gira in più | un Deployment Go | un Deployment Go (predefinito 1 replica, 100m CPU, 512Mi richiesti) | niente su Envoy Gateway; il Verificatore anche su agentgateway |
| Lavoro in Varco | chart, configurazione, driver | driver, più capire se è acceso | contatore, client dell'archivio, driver; gRPC in C1 |
| Dipendenze Go nuove | nessuna | nessuna | client dell'archivio; gRPC in C1 |
| Archivio obbligatorio | sì, se installato | sì, se acceso | no: senza, resta il limite per replica |
| Archivio fermo | errore: decide `failureMode` | errore: decide `failClosed`, uguale per tutti | lo decide il codice di Varco |
| Un totale durante un cambio di indirizzo | sì, se il descrittore nomina l'API | no, un contatore per rotta | sì, se la chiave nomina l'API |
| Corpo del 429 | vuoto | vuoto | scelto da Varco |
| Salti di rete in più | proxy → servizio → archivio | proxy → servizio → archivio | API Protetta su Envoy Gateway: solo Verificatore → archivio |

Le righe su lavoro, cambio di indirizzo, corpo e salti sono **[dedotto]**; le altre vengono dalla sezione 4.

Altre strade viste e non approfondite, per Envoy Gateway: `EnvoyExtensionPolicy` con `extProc` può nominare un servizio, ma è un protocollo in più per fare ciò che `extAuth` fa già; `EnvoyPatchPolicy` potrebbe cambiare il cluster, ma va accesa dall'Operatore e Varco la tratta da conflitto.

## 3. Confronto degli archivi

| | Valkey 9.2.2 | Redis 8.12.2 | Dragonfly 2.2.1 |
|---|---|---|---|
| Documentazione ufficiale | [valkey.io/docs](https://valkey.io/docs/) | [redis.io/docs](https://redis.io/docs/latest/) | [dragonflydb.io/docs](https://www.dragonflydb.io/docs) |
| Licenza | BSD a 3 clausole ([COPYING](https://github.com/valkey-io/valkey/blob/9.2.2/COPYING)) | A scelta RSALv2, SSPLv1 o AGPLv3 ([LICENSE.txt](https://github.com/redis/redis/blob/8.12.2/LICENSE.txt)) | **DSAL**, sorgente disponibile, non open source ([licenza](https://www.dragonflydb.io/docs/about/license), [testo](https://github.com/dragonflydb/dragonfly/blob/v2.2.1/LICENSE.md)) |
| Limiti d'uso | nessuno oltre alla BSD | secondo la licenza scelta | gratis in produzione fino a **100 vCPU** in totale; non come archivio a sé per terzi |
| Memoria a riposo | circa 3 MB ([FAQ](https://valkey.io/topics/faq/)) | circa 3 MB ([FAQ](https://redis.io/docs/latest/develop/get-started/faq/)) | valore non trovato; `maxmemory` di almeno 256 MB per thread, altrimenti non parte ([codice](https://github.com/dragonflydb/dragonfly/blob/v2.2.1/src/server/dfly_main.cc#L348-L351)) |
| `INCRBY`, `EXPIRE` | sì | sì | sì ([compatibilità](https://www.dragonflydb.io/docs/command-reference/compatibility)) |
| Lua (`EVAL`, `EVALSHA`) | sì | sì | sì; le chiavi vanno dichiarate in `KEYS` ([script](https://www.dragonflydb.io/docs/managing-dragonfly/scripting)) |
| `INCREX` (incremento e scadenza insieme) | dalla 9.2.0 ([comando](https://valkey.io/commands/increx/)) | dalla 8.8.0 ([comando](https://redis.io/docs/latest/commands/increx/)) | non trovato nel codice né nella tabella |
| TLS | sì, opzione di compilazione ([TLS](https://valkey.io/topics/tls/)) | sì, opzione di compilazione ([TLS](https://redis.io/docs/latest/operate/oss_and_stack/management/security/encryption/)) | sì, `--tls` ([TLS](https://www.dragonflydb.io/docs/managing-dragonfly/using-tls)) |
| Password | `requirepass`, ACL ([sicurezza](https://valkey.io/topics/security/)) | `requirepass`, ACL ([sicurezza](https://redis.io/docs/latest/operate/oss_and_stack/management/security/)) | `requirepass` ([TLS e password](https://www.dragonflydb.io/docs/managing-dragonfly/using-tls)), ACL ([ACL](https://www.dragonflydb.io/docs/managing-dragonfly/acl)) |
| Provato da `envoyproxy/ratelimit` | sì, in CI, solo la versione di Debian | sì | no; citato come compatibile |

- Dragonfly fino alla 2.0.x resta sotto BSL 1.1 **[doc]**. Dalla 2.1 la licenza vieta di disattivare gli strumenti con cui misura l'uso (§4 e §6) **[doc]**. Un controllo giornaliero delle versioni invia anche dati anonimi sull'installazione; il flag `version_check` è acceso di norma ([codice](https://github.com/dragonflydb/dragonfly/blob/v2.2.1/src/server/dfly_main.cc#L113-L116)). Non è chiaro se spegnerlo violi la licenza: **non trovato**.
- La documentazione di Dragonfly chiede almeno 4 GB di RAM "to get the benefits" ([avvio](https://www.dragonflydb.io/docs/getting-started/docker)). Per pochi contatori è fuori misura **[dedotto]**.
- Varco non installa e non distribuisce nessuno dei tre: la licenza riguarda chi installa l'archivio **[dedotto, non è un parere legale]**.
- `INCREX` ha opzioni diverse in Valkey e Redis, e manca in Dragonfly: non va usato se si accettano tutti.

## 4. Prove

### 4.1 agentgateway

- `global` accetta `backendRef` oppure `url`, `failureMode`, `domain`, fino a 16 `descriptors` **[doc]** ([tipi](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L3488-L3516)). Sta accanto a `local` nella stessa struttura ([tipi](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L3429-L3440)).
- Un `backendRef` nello stesso namespace non chiede `ReferenceGrant` **[codice]** ([traffic_plugin.go](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/plugins/traffic_plugin.go#L2057-L2082)).
- Chiama `ShouldRateLimit`; un errore con `FailClosed` dà **500** **[codice]** ([remoteratelimit.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/http/remoteratelimit.rs#L440-L467)).
- L'attesa è di **10 secondi** se non si cambia, con una seconda `AgentgatewayPolicy` che punta al servizio e imposta `backend.http.requestTimeout` **[doc]** ([limite globale](https://agentgateway.dev/docs/kubernetes/latest/documentation/security/rate-limit/global/)). Quindi `FailOpen` da solo non basta: con un servizio muto ogni richiesta aspetta 10 secondi **[dedotto]**.
- `limitOverride` è CEL, per esempio `{"unit":"minute","requestsPerUnit":5}`. Se l'espressione fallisce il descrittore è saltato e il limite non c'è **[doc]** (stessa pagina).
- Ordine: Chiave, `extAuth`, limite locale, limite globale **[codice]** ([httpproxy.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/httpproxy.rs#L265-L339)). Una richiesta con 401 non consuma il contatore condiviso **[dedotto]**.
- Il corpo del 429 globale è `raw_body` della risposta del servizio, non `rate limit exceeded` **[codice]** ([mod.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/mod.rs#L650-L670)). `envoyproxy/ratelimit` non lo riempie. Varco riconosce il 429 del Gateway dal corpo (`ThrottleBody`): con A e B va cambiato **[dedotto]**.
- Le metriche danno `reason="RateLimit"` sia al 429 globale sia all'errore del servizio **[codice]** ([mod.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/mod.rs#L91-L94)).
- C2: `extAuth.http` passa a chi chiama la risposta del servizio quando non è 2xx, quindi un 429 arriva; anche un 5xx, e `FailOpen` copre solo la mancata risposta **[codice]** ([ext_authz.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/http/ext_authz.rs#L815-L835)). Il motivo nelle metriche diventa `ExtAuth`, e il traffico del pannello non lo conterebbe come limite **[dedotto]**.

### 4.2 Envoy Gateway

- `GlobalRateLimit` ha solo `rules` **[codice]** ([ratelimit_types.go](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/ratelimit_types.go#L46-L60)).
- L'indirizzo è `envoy-ratelimit.<namespace del controller>:8081` **[codice]** ([resource.go](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/infrastructure/kubernetes/ratelimit/resource.go#L103-L123), [runner.go](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/runner/runner.go#L353-L358), [globalresources.go](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/globalresources.go#L78-L89)).
- Impostazioni dell'installazione: `backend`, `timeout`, `failClosed`, `serviceSettings` **[doc]** ([tipi](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/envoygateway_types.go#L757-L801)). L'URL può venire da un `Secret` del namespace di Envoy Gateway ([tipi](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/envoygateway_types.go#L881-L922)). Non c'è un campo per la password né per una CA privata: si passano con variabili d'ambiente del Deployment (`REDIS_AUTH`, `REDIS_TLS_CACERT`), che Envoy Gateway aggiunge alle sue **[dedotto]** dal [codice](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/infrastructure/kubernetes/resource/resource.go#L54-L70).
- Senza questa configurazione: "enable Ratelimit in the EnvoyGateway config" **[codice]** ([backendtrafficpolicy.go](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/backendtrafficpolicy.go#L2612-L2618)). Le rotte rispondono 500 ([ricerca](envoy-gateway.md), sezione 3).
- Dalla 1.10.1 il servizio rifiuta chi non ha un certificato con nome `*.<namespace di Envoy Gateway>` **[doc]** ([note 1.10.1](https://github.com/envoyproxy/gateway/blob/v1.10.1/release-notes/v1.10.1.yaml#L19)).
- `local` e `global` insieme sono ammessi **[codice]** ([backendtrafficpolicy.go](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/backendtrafficpolicy.go#L2641-L2673)).
- Una regola non `shared` conta per rotta **[codice]** ([ratelimit.go](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/ratelimit.go#L264-L277)). `shared` conta tra i bersagli della stessa policy ([tipi](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/ratelimit_types.go#L125-L130)).
- Ordine dei filtri: `ext_authz`, limite locale, limite globale **[codice]** ([httpfilters.go](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/httpfilters.go#L117-L146)).

### 4.3 Contare nel Verificatore, con Envoy Gateway

- In Envoy una risposta 5xx del servizio di autorizzazione è un errore; ogni altra che non sia 200 è un rifiuto, passato con stato e corpo **[codice]** ([ext_authz_http_impl.cc](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/common/ext_authz/ext_authz_http_impl.cc#L416-L425)). Tutti gli header passano, tranne `Host`, perché Envoy Gateway non imposta `allowed_client_headers` ([stesso file](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/common/ext_authz/ext_authz_http_impl.cc#L233-L247), [extauth.go](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/extauth.go#L184-L241)). Quindi anche `Retry-After`.
- **API Protetta.** Il Verificatore controlla la Chiave, poi conta: un 401 non consuma nulla. Se l'archivio non risponde deve dire 200 a una Chiave valida, non 5xx: un 5xx chiuderebbe l'API **[dedotto]**. L'attesa sull'archivio va tenuta molto sotto i 3 s di `extAuth`.
- **API Pubblica.** Serve `extAuth` anche qui, con `failOpen: true`: altrimenti un Verificatore fermo chiuderebbe un'API che oggi non ne dipende. Con `failOpen: true` il filtro è saltato anche se la sua configurazione non è valida **[doc]** ([tipi](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/ext_auth_types.go#L48-L58)): per una Pubblica costa solo il limite.
- **Nuovi tentativi.** Il driver chiede fino a 3 nuovi tentativi sui 5xx. Una richiesta contata la cui risposta si perde è contata due volte **[dedotto]**. L'errore è verso il rifiuto e raro.
- **Dove sta il numero.** Nel percorso della policy, o in un `ConfigMap`. Il percorso cambia la `SecurityPolicy`, e quindi il listener: le connessioni aperte si chiudono, come a ogni Deploy di una Protetta. Il `ConfigMap` lo evita, ma il Verificatore oggi legge solo quelli delle Chiavi **[dedotto]**.
- La password dell'archivio può arrivare da un `Secret` montato nel pod: il ruolo del Verificatore resta di sola lettura sui `ConfigMap` **[dedotto]**.

### 4.4 `envoyproxy/ratelimit`

- Finestra **fissa**, allineata all'orologio del servizio: `INCRBY` e `EXPIRE` in una pipeline **[codice]** ([fixed_cache_impl.go](https://github.com/envoyproxy/ratelimit/blob/f69b44cd18133df11624d453f0020ee1f4b5a3e3/src/redis/fixed_cache_impl.go#L37-L40), [cache_key.go](https://github.com/envoyproxy/ratelimit/blob/f69b44cd18133df11624d453f0020ee1f4b5a3e3/src/limiter/cache_key.go#L109-L110)). `EVAL` serve solo ai rimborsi.
- Accetta il limite dentro la richiesta, ma solo se il `domain` è configurato; con un dominio ignoto non c'è limite **[codice]** ([config_impl.go](https://github.com/envoyproxy/ratelimit/blob/f69b44cd18133df11624d453f0020ee1f4b5a3e3/src/config/config_impl.go#L458-L469), [L629](https://github.com/envoyproxy/ratelimit/blob/f69b44cd18133df11624d453f0020ee1f4b5a3e3/src/config/config_impl.go#L629-L650)). Con agentgateway basta quindi un file fisso con un dominio vuoto **[dedotto]**.
- Password, TLS, CA, certificato client, Sentinel e Cluster con variabili d'ambiente **[doc]** ([README](https://github.com/envoyproxy/ratelimit/blob/f69b44cd18133df11624d453f0020ee1f4b5a3e3/README.md#redis)). L'attesa su Redis è 10 s di norma, ma smette alla scadenza di chi chiama.
- Valkey è provato in CI con la stessa serie di prove di Redis **[doc]** ([README](https://github.com/envoyproxy/ratelimit/blob/f69b44cd18133df11624d453f0020ee1f4b5a3e3/README.md#valkey)). Licenza Apache 2.0.

### 4.5 Quale conteggio

| | Comandi | Effetto |
|---|---|---|
| Finestra fissa | `INCRBY`, `EXPIRE` in pipeline | Una chiave per API. A cavallo di due finestre può passare fino al doppio |
| Finestra scorrevole a due contatori | `EVAL` con due chiavi dichiarate (e la stessa hash tag per Cluster) | Approssimata, senza il picco |
| GCRA (una chiave) | `EVAL`, `TIME` | Distribuisce le richieste nel tempo; il più vicino al secchio di gettoni dei limiti locali |
| Registro in `ZSET` | `ZADD`, `ZREMRANGEBYSCORE` | Esatto, ma la memoria cresce con le richieste |

I comandi ci sono in tutti e tre; gli effetti sono **[dedotto]**. Un riavvio dell'archivio senza persistenza azzera i contatori: al più una finestra in più.

### 4.6 Che cosa serve in Go

| | Licenza | Dipendenze a runtime | Archivi |
|---|---|---|---|
| [`go-redis` v9.24.1](https://github.com/redis/go-redis/blob/v9.24.1/go.mod) | BSD a 2 clausole | 5 moduli piccoli | Ufficialmente solo le ultime Redis ([README](https://github.com/redis/go-redis/blob/v9.24.1/README.md#supported-versions)); Valkey e Dragonfly non citati |
| [`valkey-go` v1.0.81](https://github.com/valkey-io/valkey-go/blob/v1.0.81/go.mod) | Apache 2.0 | `golang.org/x/sys` | L'ambiente di prova ha Valkey 8.0, Redis 8.6 e **Dragonfly 1.20.1** ([compose](https://github.com/valkey-io/valkey-go/blob/v1.0.81/docker-compose.yml)) |

- `valkey-go` ha un modulo a parte, [`valkeylimiter`](https://github.com/valkey-io/valkey-go/tree/v1.0.81/valkeylimiter), con finestra fissa e GCRA **[doc]**. Usa di norma la cache lato client: va spenta con `DisableCache`, perché Dragonfly copre `CLIENT TRACKING` solo in parte **[dedotto]**.
- Nessuno dei due è provato con Dragonfly 2.x, per quanto trovato.
- C1 chiede un server gRPC: `google.golang.org/grpc` e i tipi di `go-control-plane/envoy`, oggi non compilati in Varco. L'ADR 0007 ha scartato gRPC per questo motivo.

### 4.7 Latenza

- Nessuna misura pubblicata dai tre progetti. Il benchmark di Envoy Gateway non contiene limiti ([test/benchmark](https://github.com/envoyproxy/gateway/tree/v1.10.1/test/benchmark)).
- Unico ordine di grandezza trovato: la rete a 1 Gbit/s aggiunge di norma circa 200 µs, secondo [Redis](https://redis.io/docs/latest/operate/oss_and_stack/management/optimization/latency/). Non è una misura di questo percorso.
- **[dedotto]** Su un'API Protetta con Envoy Gateway, C aggiunge un solo giro (Verificatore → archivio); A e B ne aggiungono due.

## 5. Opzioni e conseguenze

1. **Solo agentgateway, con A.** Poco codice. Envoy Gateway resta per replica: la differenza tra i driver cresce, contro lo scopo della mappa.
2. **A per agentgateway e B per Envoy Gateway.** Nessun contatore da scrivere. L'archivio si configura in due posti, il guasto si comporta in due modi, e Varco non può sapere dal suo namespace se B è acceso: sbagliare dà 500 a un'API.
3. **C1: il Verificatore conta per entrambi**, con gRPC per agentgateway e `extAuth` per Envoy Gateway. Un indirizzo, un comportamento, un 429 con il corpo già noto. Costa gRPC, e porta il Verificatore anche su agentgateway.
4. **C2: come C1, ma `extAuth` HTTP anche su agentgateway.** Niente gRPC. Le metriche perdono il motivo `RateLimit`, e una policy `extAuth` altrui sulla rotta può prendere il posto del limite.
5. **Non farlo in 0.6.0.** Resta `limite ÷ repliche`, che il pannello già calcola.

**Raccomandazione** (non una decisione): la **3**.

- Aperto quando l'archivio o il conteggio sono fermi, con il limite locale sempre presente come rete. Un limite non è una protezione: non deve chiudere un'API.
- Attesa breve sull'archivio, da fissare con la prova 3. Su agentgateway, anche la policy che abbassa i 10 secondi.
- Finestra fissa con `INCRBY` ed `EXPIRE`, senza Lua: è ciò che fa `envoyproxy/ratelimit` e usa solo i comandi più comuni. GCRA se la prova mostra che il doppio a cavallo delle finestre disturba.
- `valkey-go`, per le dipendenze e perché prova anche Dragonfly.
- Suggerire Valkey nella documentazione. Per Dragonfly, scrivere accanto al link che dalla 2.1 la licenza ha un tetto di 100 vCPU.

Se gRPC resta escluso come nell'ADR 0007, la **4** è il ripiego.

## 6. Che cosa può dire solo un cluster

Base comune: `dev/cluster/e2e.sh`, una volta per driver (`IMPLEMENTATION=agentgateway` e `envoy-gateway`), 3 repliche del proxy, Valkey 9.2.2 senza persistenza, un'API con 60 richieste al minuto. Il contatore può essere un prototipo.

1. **Un totale solo.** All'inizio di un minuto, 300 richieste, ognuna su una connessione nuova. Atteso: 60 risposte 200 e 240 risposte 429. Ripetere su un'API Pubblica e durante un cambio di indirizzo, sommando i due indirizzi.
2. **Il 429 arriva intero.** Con Envoy Gateway, il Verificatore risponde 429 con `Retry-After` e un corpo. Controllare stato, header e corpo da fuori, e che il Backend non veda la richiesta.
3. **Latenza.** 200 richieste al secondo per 5 minuti, con un limite mai raggiunto. Confrontare p50 e p99 in quattro casi: senza limite, limite locale, condiviso, condiviso con TLS verso l'archivio. Da qui l'attesa massima.
4. **Archivio fermo.** Durante 100 richieste al secondo: cancellare il pod dell'archivio; poi, a parte, renderlo muto con una `NetworkPolicy` che scarta i pacchetti. Contare gli errori e misurare il p99. Atteso: nessun 5xx, il limite locale tiene, nessuna richiesta senza Chiave passa.
5. **Servizio che conta fermo.** Lo stesso con zero repliche del Verificatore. Su Envoy Gateway una Protetta rifiuta (come oggi) e una Pubblica risponde. Su agentgateway entrambe rispondono, con e senza la policy sui 10 secondi: misurare l'attesa.
6. **gRPC su agentgateway.** Un `Service` nel namespace di Varco, con e senza `appProtocol: kubernetes.io/h2c`: verificare che la chiamata arrivi. Non è chiaro dal codice letto se serva.
7. **401 e contatore.** 100 richieste senza Chiave, poi 60 con: tutte e 60 devono avere 200.
8. **I tre archivi.** Le prove 1 e 4 con Redis 8.12.2 e Dragonfly 2.2.1, con password e TLS con una CA privata. Annotare la memoria a riposo dal `cgroup` del pod: per Dragonfly non è stata trovata.
9. **Cambio del limite.** Con richieste continue su connessioni aperte, passare da 60 a 120: contare i 500 e i 503. Dice se il numero può stare nella policy.
