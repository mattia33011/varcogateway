# Envoy Gateway: registrare le chiamate di una API, corpi compresi

Ricerca per il ticket [#65](https://github.com/mattia33011/varcogateway/issues/65). Data: 2026-12-25.

**Versioni.** Envoy Gateway **v1.10.1**, che installa **Envoy v1.40.2** ([shared_types.go#L30](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/shared_types.go#L30)). Solo fonti primarie: documentazione ufficiale e sorgenti a questi tag. **Nulla di questo documento è stato provato su un cluster.**

Ogni fatto porta un segno: **[DOC]** dichiarato dalla documentazione, dalle note di rilascio o dai commenti dell'API; **[CODICE]** letto nel sorgente; **[DEDOTTO]** conseguenza ricavata dalle fonti, non verificata.

## 1. Le risposte

**Che cosa può portare l'access log? I corpi?** Stato, tempi, percorso, rotta e gli header **indicati per nome**. **Non i corpi**: in Envoy 1.40.2 non c'è un operatore per i corpi di richiesta e risposta, nemmeno recente. L'unico che ne porta uno è `%LOCAL_REPLY_BODY%`, per le sole risposte scritte da Envoy. Si può filtrare per rotta, ma si configura **solo nell'`EnvoyProxy`**, che è dell'Operatore. Non serve allo scopo.

**`EnvoyExtensionPolicy` vede entrambi i corpi su una rotta sola?** Sì, con `extProc` e con Lua; Wasm anche, ma non vede le chiamate rifiutate con 401. La policy sta nel namespace della rotta, quindi di Varco: niente più scritture nel namespace del Gateway.

- **Costo.** `extProc` con `shadowMode: true` manda una copia senza aspettare risposta. Copia però i corpi **interi** (nessun tetto), e un ricevitore lento **rallenta** la chiamata.
- **Servizio spento.** Con `shadowMode: true` **e** `failOpen: true` la chiamata passa. `shadowMode` da solo non basta: senza `failOpen` un errore gRPC dà 500.
- **Stream, WebSocket, gRPC.** Con `Streamed` i pezzi passano senza essere trattenuti. I trailer (quindi `grpc-status`) non arrivano. Con `Buffered` gli stream si romperebbero.

**Gli header segreti si possono togliere prima che escano dal proxy?**

- `extProc`: **no**. Envoy saprebbe farlo (`forward_rules`), Envoy Gateway non lo espone. La sola Chiave delle chiamate accettate si può togliere prima, con un header di risposta del Verificatore; restano i cookie, gli altri segreti e tutte le API Pubbliche. Quindi **chi riceve la copia non può essere Varco**: serve un servizio in mezzo che li tolga, come fa oggi agentgateway.
- Lua: **sì**, lo script manda solo ciò che vuole.

**Metterla o toglierla sostituisce il listener?** Con `extProc` e Wasm **sì, a ogni inizio e a ogni fine**. Con Lua solo alla **prima** policy Lua del Gateway e alla rimozione dell'ultima. Le connessioni non cadono subito: si svuotano, 60 secondi per default, e quelle ancora aperte alla fine (WebSocket, stream) vengono chiuse. È lo stesso effetto di un Deploy di un'API Protetta. Forse si evita con una policy permanente ([§3.5](#35-il-listener)).

**Quale si accende per minuti e sparisce di sicuro se Varco muore?** Nessuna da sola quanto agentgateway, dove la scadenza è nel filtro del proxy.

- Lua: la scadenza può stare **nello script**, quindi il proxy smette da sé.
- `extProc`: la policy non ha scadenza. Il servizio in mezzo può scartare tutto dopo la fine, ma il proxy continua a copiargli i dati finché la policy esiste. Un `ownerReference` verso il Pod di Varco la fa cancellare da Kubernetes quando il Pod sparisce.

## 2. Confronto

| | Access log (`EnvoyProxy`) | `extProc` in `shadowMode` | Lua | Wasm | Tap / `EnvoyPatchPolicy` |
|---|---|---|---|---|---|
| Corpi | No | Entrambi, interi, a pezzi | Entrambi, tagliabili nello script | Entrambi | Entrambi, tagliabili |
| Una sola rotta | Con un filtro CEL | Sì | Sì | Sì | Tutto a mano |
| Tocca risorse dell'Operatore | **Sì** | No | No | No | Sì, e va in conflitto con il driver |
| Va acceso in Envoy Gateway | No | **No** | **Sì, due opzioni** | Sì, una, per chiamare fuori | Sì, sconsigliato |
| 401 del Verificatore | Sì | Sì, senza header e corpo della richiesta | Sì, senza corpo della richiesta | **No** | Dipende da dove si mette |
| 429 del limite | Sì | Sì, richiesta compresa | Sì, richiesta compresa | Sì, richiesta compresa | Come sopra |
| Segreti tolti nel proxy | Per costruzione: header scelti per nome | **No** | **Sì** | Sì | No |
| Ricevitore spento | La chiamata passa | Passa, con `failOpen: true` | **500**, se il ricevitore è un `Service` senza endpoint | **500**, stesso motivo | Non esaminato |
| Ricevitore lento | Non esaminato | **Rallenta la chiamata** | Non aspetta (chiamata asincrona) | Non esaminato | Non esaminato |
| Listener | Cambia | Cambia a ogni inizio e fine | Solo alla prima e all'ultima policy | Cambia a ogni inizio e fine | Cambia |
| Fine scritta nella configurazione | Possibile nel CEL **[DEDOTTO]** | **No** | **Sì** | Sì, nel modulo | No |
| Che cosa manca a Varco | — | Un servizio gRPC che toglie i segreti | Uno script e un ricevitore HTTP | Un modulo da compilare e pubblicare | — |

### Le opzioni

**A. `extProc` in `shadowMode` verso un servizio di Varco che toglie i segreti** — *raccomandazione di questa ricerca, non una decisione.* Non chiede nulla all'Operatore oltre al chart e non può fermare una chiamata se il servizio è spento. Il servizio taglia a 16 KB, toglie gli header segreti e manda a Varco lo stesso OTLP di oggi, così `internal/recording` cambia poco. Conseguenze:

- i segreti escono dal proxy e arrivano, in chiaro nel cluster, a un processo di Varco che non è il pannello. È ciò che la Chiave fa già con il Verificatore ([ADR 0007](../adr/0007-verificatore-per-envoy-gateway.md)), ma ora anche cookie e corpi;
- entra gRPC, che l'ADR 0007 aveva scartato per non aggiungere dipendenze: con i corpi `extProc` parla solo gRPC;
- l'[ADR 0005](../adr/0005-registrazione-delle-chiamate-su-richiesta.md) aveva scartato `ext_proc` perché un guasto fermerebbe il traffico e perché rallenta. `shadowMode` con `failOpen` toglie il primo motivo e **solo in parte** il secondo;
- il servizio può stare dentro il Verificatore (nessun Pod in più, ma i corpi di un'API trafficata passerebbero dal processo da cui dipendono tutte le API Protette) o in un `Deployment` a parte con la stessa immagine, installato solo se la registrazione è accesa. Il secondo sembra più prudente.

**B. Lua.** È la più vicina ad agentgateway: segreti tolti nel proxy, corpi tagliati, scadenza nello script, listener quasi mai toccato. Ma chiede all'Operatore `enableLua` ed `enableExtensionBackends`, spenti per default, e se il ricevitore resta senza endpoint **l'API registrata risponde 500**. Con il pannello a una replica sola basta un suo riavvio.

**C. Solo i metadati, senza corpi, con l'access log.** Richiede l'`EnvoyProxy` dell'Operatore: Varco potrebbe solo documentare che cosa scriverci. Contraria alla richiesta del ticket.

**D. Non registrare su Envoy Gateway.** La differenza resta, con questo documento come motivo.

## 3. Le prove

### 3.1 Access log

- `EnvoyProxy.spec.telemetry.accessLog` è l'unico posto dove Envoy Gateway lo configura; ha formato, `matches` in CEL e destinazioni file, ALS e OpenTelemetry ([envoyproxy_accesslogging_types.go#L10-L135](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/envoyproxy_accesslogging_types.go#L10-L135)) **[CODICE]**. Il CEL può scegliere una rotta ([task](https://gateway.envoyproxy.io/docs/tasks/observability/proxy-accesslog/)) **[DOC]**.
- L'`EnvoyProxy` si aggancia dalla `GatewayClass` o da `Gateway.spec.infrastructure.parametersRef` ([contexts.go#L110](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/contexts.go#L110)) **[CODICE]**. `mergeType` lo fonde con quello meno specifico ([envoyproxy_types.go#L263-L269](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/envoyproxy_types.go#L263-L269)) **[DOC]**, ma per usarne uno proprio Varco dovrebbe comunque modificare il `Gateway`, che è dell'Operatore **[DEDOTTO]**.
- Corpi: cercati nell'[elenco degli operatori](https://github.com/envoyproxy/envoy/blob/v1.40.2/docs/root/configuration/advanced/substitution_formatter.rst#L1617) e nei [formatter](https://github.com/envoyproxy/envoy/tree/v1.40.2/source/extensions/formatter); c'è solo `%LOCAL_REPLY_BODY%`. Il protocollo ALS ha solo le dimensioni ([accesslog.proto#L496-L532](https://github.com/envoyproxy/envoy/blob/v1.40.2/api/envoy/data/accesslog/v3/accesslog.proto#L496-L532)) **[CODICE]**. Un altro filtro potrebbe scrivere un corpo nei metadati dinamici, che l'access log sa stampare: servirebbero sia Lua sia l'`EnvoyProxy` **[DEDOTTO]**.
- Gli access log sono dentro il listener ([listener.go#L231](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/listener.go#L231), [#L378](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/listener.go#L378)): cambiarli lo cambia **[CODICE]**.

### 3.2 `extProc`

- Campi: `processingMode` (`Streamed`, `Buffered`, `BufferedPartial`, `FullDuplexStreamed`), `attributes`, `failOpen`, `shadowMode`, `messageTimeout`. Con `shadowMode` è ammesso solo `Streamed` ([ext_proc_types.go](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/ext_proc_types.go#L72)) **[CODICE]**.
- `shadowMode` è l'`observability_mode` di Envoy: manda ogni parte senza fermare la catena e ignora le risposte ([ext_proc.proto#L288](https://github.com/envoyproxy/envoy/blob/v1.40.2/api/envoy/extensions/filters/http/ext_proc/v3/ext_proc.proto#L288)) **[DOC]**.
- **Non è però gratis.** Se il ricevitore non legge, il controllo di flusso frena la chiamata, anche in questa modalità: lo provano due test di Envoy, `SidestreamPushbackDownstreamObservabilityMode` e `SidestreamPushbackUpstreamObservabilityMode` ([ext_proc_integration_test.cc#L4687](https://github.com/envoyproxy/envoy/blob/v1.40.2/test/extensions/filters/http/ext_proc/ext_proc_integration_test.cc#L4687), [#L4755](https://github.com/envoyproxy/envoy/blob/v1.40.2/test/extensions/filters/http/ext_proc/ext_proc_integration_test.cc#L4755)) **[CODICE]**. Il servizio deve quindi leggere e scartare sempre, senza mai aspettare Varco **[DEDOTTO]**.
- **Guasto, nel proxy.** Un errore gRPC senza `failOpen` manda una risposta di errore al chiamante, senza eccezioni per `observability_mode` ([ext_proc.cc#L2066](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/http/ext_proc/ext_proc.cc#L2066)) **[CODICE]**.
- **Guasto, nel controller.** Un `Service` senza endpoint pronti è un errore di traduzione ([route.go#L3319](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/route.go#L3319)): senza `failOpen` la rotta diventa un 500 fisso, con `failOpen` il filtro sparisce dalla rotta ([envoyextensionpolicy.go#L1144-L1180](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/envoyextensionpolicy.go#L1144-L1180)) **[CODICE]**. Sparisce anche dal listener, che quindi cambia un'altra volta **[DEDOTTO]**.
- **Nessun tetto ai corpi**: con `Streamed` ogni pezzo è copiato intero ([ext_proc.cc#L1233](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/http/ext_proc/ext_proc.cc#L1233)) **[CODICE]**. Riguarda solo la rotta registrata, mentre agentgateway tiene una copia dei corpi di tutto il Gateway. Il servizio può chiudere lo stream quando ha abbastanza, ma perderebbe la risposta.
- **`Buffered` è da evitare**: oltre il buffer il chiamante riceve un errore ([ext_proc_types.go](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/ext_proc_types.go#L15-L26)) **[DOC]**, e il buffer predefinito del listener è di 32 KiB ([listener.go#L49](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/listener.go#L49)) **[CODICE]**.
- **Header**: il filtro manda tutti gli header non esclusi da `forward_rules` ([ext_proc.proto#L249](https://github.com/envoyproxy/envoy/blob/v1.40.2/api/envoy/extensions/filters/http/ext_proc/v3/ext_proc.proto#L249)), e Envoy Gateway non imposta quel campo ([extproc.go#L99-L162](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/extproc.go#L99-L162)) **[CODICE]**.
- **Trailer**: con `Streamed` non sono mandati ([extproc.go#L231-L262](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/extproc.go#L231-L262)) **[CODICE]**. Se ci sono, nemmeno l'ultimo pezzo dice di essere l'ultimo: la fine si capisce dalla chiusura dello stream, rinviata fino a 5 secondi **[DEDOTTO]**.
- **WebSocket**: una rotta che ammette l'upgrade usa la stessa catena di filtri ([config.cc#L912](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/network/http_connection_manager/config.cc#L912)) **[CODICE]**, quindi i frame dovrebbero arrivare come pezzi di corpo **[DEDOTTO]**.

### 3.3 Ordine dei filtri, e le chiamate rifiutate

Ordine predefinito: CORS, header, `ext_authz`, Lua, `ext_proc`, Wasm, RBAC, limite locale, limite globale ([httpfilters.go#L89-L168](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/httpfilters.go#L89-L168)) **[CODICE]**. `EnvoyProxy.spec.filterOrder` può cambiarlo.

Una risposta scritta da un filtro ripercorre **tutti** i filtri dal lato della risposta, anche quelli che non hanno visto la richiesta ([filter_manager.cc#L1056](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/http/filter_manager.cc#L1056)) **[CODICE]**. Quindi:

- **429** (dopo): `extProc`, Lua e Wasm hanno già visto la richiesta e vedono la risposta.
- **401** (prima): `extProc` vede solo la risposta; il codice prevede il caso ([ext_proc.cc#L1388](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/http/ext_proc/ext_proc.cc#L1388)). Metodo e percorso si possono chiedere come `attributes` della risposta, perché gli attributi si calcolano anche sugli header della richiesta ([#L1657](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/http/ext_proc/ext_proc.cc#L1657)) **[CODICE]**. Gli header e il corpo di una chiamata rifiutata non si vedono: per la Chiave sbagliata è un bene, ma è **meno di oggi** con agentgateway.
- Lua legge gli header della richiesta anche dalla risposta, con `requestHeaders()` ([doc](https://www.envoyproxy.io/docs/envoy/v1.40.2/configuration/http/http_filters/lua_filter)) **[DOC]**.
- Wasm crea il contesto quando vede la richiesta ([context.cc#L1661](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/common/wasm/context.cc#L1661)) e senza contesto salta la risposta ([#L1743](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/common/wasm/context.cc#L1743)): i 401 non li vede **[CODICE]**.
- Il 503 del cancello è la risposta di un backend come un altro: la policy va sulla rotta intera, che copre entrambe le regole **[DEDOTTO]**.

### 3.4 La Chiave e gli altri segreti

- Il Verificatore può rispondere al 200 con `x-envoy-auth-headers-to-remove: authorization`: Envoy toglie quell'header dalla richiesta ([external_auth.proto#L90-L96](https://github.com/envoyproxy/envoy/blob/v1.40.2/api/envoy/service/auth/v3/external_auth.proto#L90-L96) **[DOC]**, [ext_authz_http_impl.cc#L429](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/common/ext_authz/ext_authz_http_impl.cc#L429) **[CODICE]**), e lo fa prima di `ext_proc`. La Chiave di una chiamata accettata non uscirebbe più verso nessuno oltre al Verificatore **[DEDOTTO]**. Costa una riga e vale anche senza registrazione.
- Non basta: su un'API Pubblica il Verificatore non è interrogato, e `Cookie`, `X-Api-Key` e simili restano.
- **`x-varco-pass` finirebbe nella copia.** Lo aggiunge il Verificatore prima di `ext_proc`, apre il cancello della rotta e il suo nome **non** corrisponde a `driver.SecretNames`. Va escluso per nome **[DEDOTTO]**.

### 3.5 Il listener

- `extProc` e Wasm aggiungono un filtro per policy al listener, spento, e lo accendono sulla rotta ([extproc.go#L38-L93](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/extproc.go#L38-L93)) **[CODICE]**. La prima rotta e l'ultima cambiano quindi il listener.
- Lua no: dalla 1.10.0 gli script viaggiano con le rotte e il listener ha posti vuoti a blocchi di 10. È ricostruito solo alla prima policy Lua, all'ultima o al cambio di blocco ([note v1.10.0](https://github.com/envoyproxy/gateway/blob/v1.10.1/release-notes/v1.10.0.yaml#L121)) **[DOC]**.
- Quando cambiano solo le catene di filtri Envoy sostituisce solo quelle ([listener_impl.cc#L1462](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/listener_manager/listener_impl.cc#L1462)); le vecchie si svuotano e alla fine **chiudono di forza** ciò che resta ([listener_manager_impl.cc#L997-L1006](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/listener_manager/listener_manager_impl.cc#L997-L1006)). Il tempo è 60 s per default ([proxy_args.go#L86-L94](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/infrastructure/common/proxy_args.go#L86-L94)) **[CODICE]**.
- In HTTP tutti gli host della porta condividono una catena; in HTTPS ogni listener ha la sua ([listener.go#L560-L578](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/listener.go#L560-L578)) **[CODICE]**. Registrare un'API HTTP tocca quindi le connessioni di tutte le API HTTP di quella porta **[DEDOTTO]**.
- Una connessione rimasta sul listener vecchio non ha il filtro: le sue chiamate **non si registrano** finché non si riapre. Non apre buchi di sicurezza: il cancello della rotta resta **[DEDOTTO]**.
- **Come forse si evita** **[DEDOTTO]**: il nome del filtro dipende dalla policy, non dalla rotta ([envoyextensionpolicy.go#L1567](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/envoyextensionpolicy.go#L1567)), e il filtro non si ripete se c'è già. Una policy **permanente**, agganciata a una rotta di servizio per ogni catena di filtri, terrebbe il filtro nel listener; iniziare e finire sarebbe aggiungere e togliere un `targetRef`, cioè cambiare solo la rotta. Costa una rotta finta, e il listener cambia comunque se il servizio resta senza endpoint.

### 3.6 Lua e Wasm

- `enableLua` è spento per default ([envoygateway_types.go#L472-L478](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/envoygateway_types.go#L472-L478)). Per chiamare un servizio serve `spec.backends`, con `enableExtensionBackends`, anch'esso spento ([#L456-L463](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/envoygateway_types.go#L456-L463)) **[DOC]**.
- `bodyChunks()` legge i corpi senza trattenerli; `httpCall` con `asynchronous` non aspetta la risposta ([doc](https://www.envoyproxy.io/docs/envoy/v1.40.2/configuration/http/http_filters/lua_filter)) **[DOC]**. Uno script che sbaglia è abbandonato e la chiamata prosegue ([lua_filter.cc#L1175](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/http/lua/lua_filter.cc#L1175)) **[CODICE]**.
- Un `backends` che non si risolve dà 500, anche con `failOpen` ([envoyextensionpolicy.go#L1144-L1159](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/envoyextensionpolicy.go#L1144-L1159)) **[CODICE]**. Vale anche per Wasm.
- Uno stream o un WebSocket interrotto a metà potrebbe non arrivare mai alla riga che manda la copia **[DEDOTTO]**.
- Wasm chiede in più un modulo compilato, servito da un'immagine OCI o da un URL ([wasm_types.go#L114-L133](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/wasm_types.go#L114-L133)) **[DOC]**.

### 3.7 Tap ed `EnvoyPatchPolicy`

- Il filtro tap registra richieste e risposte, ma è dichiarato sperimentale, e nel modo documentato si comanda dall'interfaccia di amministrazione di Envoy ([doc](https://www.envoyproxy.io/docs/envoy/v1.40.2/configuration/http/http_filters/tap_filter)) **[DOC]**. Envoy Gateway non lo espone: nel sorgente non c'è un campo né un filtro registrato **[CODICE]**.
- Resterebbe `EnvoyPatchPolicy`. Da escludere: è spenta per default, la documentazione dell'API avverte che può compromettere tutto il sistema ([envoygateway_types.go#L446-L452](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/envoygateway_types.go#L446-L452)) **[DOC]**, ha per bersaglio il Gateway, e il driver tratta ogni `EnvoyPatchPolicy` come un conflitto.

### 3.8 Policy altrui: un rischio di sicurezza

Senza `mergeType` vale **solo la `EnvoyExtensionPolicy` più specifica** ([envoyextensionypolicy_types.go#L48-L54](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/envoyextensionypolicy_types.go#L48-L54)) **[DOC]**. Se l'Operatore ne ha una sul Gateway, per esempio un `extProc` o un Wasm che fa controlli, quella di Varco sulla rotta **la spegnerebbe per la durata della registrazione** **[DEDOTTO]**. `mergeType: StrategicMerge` conserva i campi che Varco non scrive, ma una lista `extProc` del genitore sarebbe probabilmente sostituita **[DEDOTTO]**. La scelta prudente è quella di oggi con `RecordRival`: se una policy altrui riguarda la rotta, il `ListenerSet` o il Gateway, Varco non registra.

### 3.9 Se Varco muore

- La policy resta. Al riavvio Varco la toglie, come oggi (`Recorder.Run`).
- La policy sta nel namespace di Varco, quindi può avere come proprietario il Pod del pannello: Kubernetes cancella un oggetto quando il proprietario non esiste più ([garbage collection](https://kubernetes.io/docs/concepts/architecture/garbage-collection/)) **[DOC]**. Non scatta se riparte solo il container (ma allora Varco pulisce da sé) e ritarda se è il nodo a sparire **[DEDOTTO]**.
- Il servizio in mezzo deve conoscere rotte e fine, per esempio da un `ConfigMap`, e scartare il resto: nulla arriva a Varco dopo la fine, anche se la policy resta **[DEDOTTO]**.

## 4. Che cosa può dire solo un cluster

Con `IMPLEMENTATION=envoy-gateway`, un'API Protetta con limite, una Pubblica, e un ricevitore `ext_proc` che scrive ciò che riceve (solo nomi degli header e dimensioni). Policy della prova:

```yaml
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: EnvoyExtensionPolicy
metadata: {name: trial-recording, namespace: varco}
spec:
  targetRefs: [{group: gateway.networking.k8s.io, kind: HTTPRoute, name: ROTTA}]
  extProc:
  - backendRefs: [{group: "", kind: Service, name: recorder-trial, port: 9002}]
    failOpen: true
    shadowMode: true
    processingMode:
      request:  {body: Streamed, attributes: [request.id, request.method, request.path, xds.route_name]}
      response: {body: Streamed, attributes: [request.id, request.method, request.path, response.code, xds.route_name]}
```

1. **Che cosa si vede.** Una chiamata con 200, una con 401 (senza Chiave e con Chiave sbagliata), una con 429, una con backend spento, un preflight. Atteso: tutte presenti; il 401 senza header della richiesta ma con metodo e percorso.
2. **La Chiave.** Aggiungere `x-envoy-auth-headers-to-remove: authorization` al 200 del Verificatore. Atteso: `authorization` assente nel ricevitore e la chiamata ancora 200. Controllare che `x-varco-pass` invece ci sia.
3. **Il listener.** Prima e dopo ogni inizio e fine, leggere dall'amministrazione di Envoy `listener_manager.listener_in_place_updated` e `listener_manager.total_filter_chains_draining`. Con un WebSocket aperto prima e 100 richieste al secondo su connessioni persistenti: contare 500 e 503 e vedere quando cade il WebSocket (atteso: circa 60 s).
4. **La policy permanente.** Ripetere la 3 con una rotta di servizio già agganciata, aggiungendo e togliendo solo il `targetRef`. Atteso: contatori fermi, WebSocket vivo. Decide se la sostituzione si può evitare.
5. **Il ricevitore che manca.** Durante il traffico: portarlo a zero repliche; poi bloccarlo con `kill -STOP`. Atteso: nessun errore; con il blocco, corpi da 10 MB frenati. Ripetere con `failOpen: false` per confermare i 500.
6. **Stream.** Server-sent events per 2 minuti, una chiamata gRPC in streaming, un WebSocket: il chiamante riceve i pezzi senza ritardo, e il ricevitore vede la fine anche se la connessione cade.
7. **Costo.** p50 e p99 senza policy, con policy, e con corpi da 1 KB e 1 MB, sulla rotta registrata e su un'altra; memoria del proxy.
8. **La fine.** Policy con `ownerReference` al Pod di Varco; cancellare il Pod con `--force`. Misurare quando sparisce la policy.
9. **Policy altrui.** Un `extProc` dell'Operatore sul Gateway, poi quello di Varco sulla rotta, senza e con `mergeType: StrategicMerge`: quale dei due è chiamato.

Se si preferisce Lua, la prova decisiva è una: ricevitore a zero repliche durante la registrazione, e vedere se l'API risponde 500.

## 5. Non trovato

- Un modo documentato per avere i corpi nell'access log.
- Un campo di Envoy Gateway che escluda header da `extProc`, o che gli dia una scadenza.
- Misure ufficiali del costo di `shadowMode`.
