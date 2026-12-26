# Registrazioni cifrate fino a Varco

Ricerca per il ticket [#81](https://github.com/mattia33011/varcogateway/issues/81). Data: 2026-12-26.

**Versioni.** agentgateway **v1.8.1**; Envoy Gateway **v1.10.1**, che installa Envoy v1.40.2. Fonti: il codice di Varco, la documentazione ufficiale e i sorgenti a questi tag. **Per questo documento non è stato provato nulla su un cluster.** Le prove citate sono quelle del ticket [#75](https://github.com/mattia33011/varcogateway/issues/75).

Segni: **[CODICE]** letto nel sorgente; **[DOC]** dichiarato dalla documentazione o dai commenti dell'API; **[DEDOTTO]** ricavato, da provare.

## 1. Le risposte

1. **agentgateway: sì.** La strada adatta è un `AgentgatewayBackend` con il TLS e la CA scritti dentro, richiamato dalla policy dell'access log. Un rinnovo con la stessa CA non chiede nulla al Gateway.
2. **Envoy Gateway: sì**, con una `BackendTLSPolicy` sul `Service` che riceve `extProc`. È lo stesso meccanismo del Verificatore.
3. **Il certificato del Verificatore può servire anche qui?** Tecnicamente sì. Meglio però condividere la **CA** e dare a ogni servizio il suo certificato. Su agentgateway il Verificatore non c'è: la CA non può dipendere dalla sua installazione.
4. **Il ricevitore può rifiutare chi non è il Gateway?** Su agentgateway lo fa già in parte, con un percorso segreto, che oggi però viaggia in chiaro. Su Envoy Gateway il percorso non si può scegliere: la via solida è un certificato client, che configura l'Operatore.

**Se la risorsa del TLS manca o è cancellata**

- **Envoy Gateway**: torna a HTTP in chiaro, senza avviso (visto nel ticket #75 per il Verificatore).
- **agentgateway: dipende da dove sta il TLS.**
  - In una `BackendTLSPolicy` sul `Service`: **torna in chiaro, come Envoy**.
  - Dentro l'`AgentgatewayBackend`: **no**. Il TLS sta nella stessa risorsa dell'indirizzo: cancellata quella, non c'è più dove inviare. Si perdono le copie, non la riservatezza.
  - Con un `url` `https://` nella policy: no, ma vale solo una CA di sistema.

Nelle tabelle, le righe su certificati scaduti o di un altro nome, rinnovo e cambio di CA sono **[DEDOTTO]**; le altre hanno la prova nella sezione 4.

## 2. agentgateway

| | A. `AgentgatewayBackend` con `policies.tls` | B. `Service` e `BackendTLSPolicy` | C. `url: https://…` |
|---|---|---|---|
| CA di Varco | Sì, da `ConfigMap` o `Secret` nel namespace del Backend | Sì, da `ConfigMap` o `ClusterTrustBundle` nel namespace del `Service` | **No**, solo quelle di sistema del proxy |
| Risorsa del TLS cancellata | **Nessun invio** | **In chiaro, senza avviso** | Non esiste: il TLS è nella policy |
| CA mancante o non valida | Nessun invio; stato `PartiallyValid` | Nessun invio; `Accepted=False` | — |
| Certificato scaduto, o di un altro nome | Nessun invio | Nessun invio | Nessun invio |
| Rinnovo, stessa CA | Niente da fare sul Gateway | Come A | Come A |
| Cambio di CA | Prima un pacchetto con la vecchia e la nuova | Come A | — |
| Le chiamate alle API | Non ne risentono | Non ne risentono | Non ne risentono |
| Certificato client | Sì, `mtlsCertificateRef`, senza l'Operatore | Solo dal `Gateway`, che è dell'Operatore | No |
| Permessi nuovi per Varco | Nessuno, se Backend e CA stanno nel suo namespace | `backendtlspolicies` | Nessuno |

Esempio di A:

```yaml
apiVersion: agentgateway.dev/v1alpha1
kind: AgentgatewayBackend
metadata: {name: varco-recording, namespace: varco}
spec:
  static: {host: varco-recording.varco.svc.cluster.local, port: 4318}
  policies:
    tls: {caCertificateRefs: [{name: varco-ca}]}   # ConfigMap, chiave ca.crt
---
# nella policy di registrazione, al posto di url
otlp:
  backendRef: {group: agentgateway.dev, kind: AgentgatewayBackend, name: varco-recording, namespace: varco}
  protocol: HTTP
  path: /<segreto>/v1/logs
```

## 3. Envoy Gateway

Vale per `extProc` con `shadowMode: true` e `failOpen: true`, la via indicata dalla [ricerca del ticket #65](https://github.com/mattia33011/varcogateway/blob/research/envoy-recording/docs/research/envoy-gateway-recording.md).

| | A. `Service` e `BackendTLSPolicy` | B. `Backend` con `spec.tls` |
|---|---|---|
| Chiede qualcosa all'Operatore | No | **Sì**, `enableBackend` |
| CA di Varco | Sì, nel namespace del `Service` | Sì, nel namespace del `Backend` |
| Risorsa del TLS cancellata | **In chiaro, senza avviso** | Nessun invio: manca la destinazione |
| CA mancante o non valida | Il filtro sparisce dalla rotta: le chiamate passano, senza copia | Come A |
| Certificato scaduto, o di un altro nome | Le chiamate passano, senza copia | Come A |
| Rinnovo, stessa CA | Niente da fare sul Gateway | Come A |
| Cambio di CA | Vecchia e nuova insieme, poi solo la nuova | Come A |
| Senza `failOpen` | Le chiamate dell'API registrata rispondono 500 | Come A |
| Certificato client | Solo da `Gateway` o `EnvoyProxy`, dell'Operatore | Sì, nel `Backend` |

Che cosa esce in chiaro quando la policy sparisce: per il Verificatore si trattava delle Chiavi, qui di **header, cookie e corpi interi**, perché `extProc` non toglie nulla. Una porta che parla solo TLS rifiuta la connessione, ma i primi dati possono essere già partiti **[DEDOTTO]**.

## 4. Le prove

### 4.1 Oggi

- Il driver scrive `url` con `protocol: HTTP` ([recording.go#L72](../../internal/driver/agentgateway/recording.go#L72)) e il chart lo compone con `http://` ([configmap.yaml#L25](../../deploy/chart/templates/configmap.yaml#L25)) **[CODICE]**.
- L'indirizzo contiene un segreto casuale, nuovo a ogni avvio ([recording.go#L160](../../internal/recording/recording.go#L160)). Chi non lo conosce riceve 404 ([#L460-L464](../../internal/recording/recording.go#L460-L464)) **[CODICE]**. Lo può leggere chi ascolta la rete, oggi, e chi può leggere le `AgentgatewayPolicy` nel namespace del Gateway **[DEDOTTO]**.
- Il ricevitore è un server HTTP senza TLS, nel processo del pannello ([cmd/varco/recording.go#L42-L56](../../cmd/varco/recording.go#L42-L56)) **[CODICE]**.

### 4.2 agentgateway

- L'access log OTLP accetta **o** `backendRef` (`Service` o `AgentgatewayBackend`) **o** `url` ([agentgateway_policy_types.go#L3746-L3777](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L3746-L3777)) **[CODICE]**.
- **`url` `https`** accende il TLS da solo, senza un campo per la CA ([traffic_plugin.go#L2104-L2119](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/plugins/traffic_plugin.go#L2104-L2119)). Senza CA si usano quelle di sistema ([backendtls.rs#L380-L388](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/http/backendtls.rs#L380-L388)) **[CODICE]**. L'indirizzo è opaco e le policy del `Service` non valgono ([#L223-L230](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L223-L230)) **[DOC]**.
- **TLS nel Backend.** `policies` ha `tls`, con `caCertificateRefs`, `verifySubjectAltNames` e `mtlsCertificateRef` ([#L603-L652](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L603-L652)). È ammesso un solo riferimento alla CA, ma il file può contenerne più d'una ([ca.go#L73-L81](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/cacert/ca.go#L73-L81)). Il TLS del Backend prevale su quello di altre policy ([binds.rs#L1375-L1394](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/store/binds.rs#L1375-L1394)) **[CODICE]**.
- **Backend cancellato.** Il controller non trova la destinazione ([reference_indexes.go#L265-L278](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/plugins/reference_indexes.go#L265-L278)) ma emette lo stesso la policy, senza destinazione ([frontend_policies.go#L237-L298](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/plugins/frontend_policies.go#L237-L298)). Il proxy la tratta come non valida ([agent_xds.rs#L4296-L4303](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/types/agent_xds.rs#L4296-L4303)); se ha ancora il riferimento ma non il Backend, dà errore ([mod.rs#L1015-L1020](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/mod.rs#L1015-L1020)) **[CODICE]**. Nessuna delle due strade porta a un invio in chiaro **[DEDOTTO]**.
- **`BackendTLSPolicy` cancellata.** Le policy della destinazione sono cercate a ogni invio ([trc.rs#L516-L520](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/telemetry/trc.rs#L516-L520), [httpproxy.rs#L5469-L5493](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/httpproxy.rs#L5469-L5493)), e senza TLS il trasporto è `Plaintext` ([#L1965-L1972](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/httpproxy.rs#L1965-L1972)) **[CODICE]**. Dal primo invio dopo la cancellazione le copie partono in chiaro, e nulla nella policy di registrazione lo segnala **[DEDOTTO]**.
- **CA mancante o non valida.** Il proxy riceve una CA vuota e non si fida di nessuno, nemmeno di quelle di sistema ([backend_policies.go#L552-L574](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/plugins/backend_policies.go#L552-L574), [caso di prova](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/translator/testdata/backends/static-tls-ca-bundle-not-found.yaml)) **[CODICE]**. La documentazione dice che con un TLS **non valido** non si torna in chiaro ([TLS verso i backend](https://agentgateway.dev/docs/kubernetes/latest/documentation/security/backendtls/)) **[DOC]**. Non parla di una policy **assente**.
- **Le chiamate non aspettano la copia.** L'invio è a lotti, in disparte ([log.rs#L2721-L2741](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/telemetry/log.rs#L2721-L2741)), con una coda di 2.048 chiamate oltre la quale si scarta ([batch_log_processor.rs#L46-L68](https://github.com/open-telemetry/opentelemetry-rust/blob/opentelemetry_sdk-0.33.0/opentelemetry-sdk/src/logs/batch_log_processor.rs#L46-L68)) **[CODICE]**. Un TLS che non funziona perde copie, non chiamate **[DEDOTTO]**.
- **Rinnovo.** Il proxy conosce la CA, non il certificato del server: con la stessa CA non cambia nulla. Una CA nuova arriva con la configurazione del Backend e vale dal lotto seguente **[DEDOTTO]**.
- **Namespace.** Dalla policy (nel namespace del Gateway) al Backend (in quello di Varco) non serve un `ReferenceGrant` con l'impostazione predefinita `route`; con `route-and-policy` sì ([settings.go#L60-L62](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/settings/settings.go#L60-L62), [#L166-L171](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/settings/settings.go#L166-L171)) **[CODICE]**. Varco scrive già `AgentgatewayBackend` e `ConfigMap` nel suo namespace ([rbac.yaml#L72-L85](../../deploy/chart/templates/rbac.yaml#L72-L85)) **[CODICE]**.

### 4.3 Envoy Gateway

- `extProc` passa dalla stessa funzione di `extAuth`, che applica il TLS ([envoyextensionpolicy.go#L1478](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/envoyextensionpolicy.go#L1478), [ext_service.go#L149-L169](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/ext_service.go#L149-L169)) **[CODICE]**. La guida ufficiale lo fa con una `BackendTLSPolicy` e una CA in un `ConfigMap` ([ext-proc](https://gateway.envoyproxy.io/docs/tasks/extensibility/ext-proc/)) **[DOC]**.
- Senza policy, e senza TLS nel `Backend`, la funzione restituisce «nessun TLS» e nessun errore ([backendtlspolicy.go#L139-L142](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/backendtlspolicy.go#L139-L142)) **[CODICE]**. Che Envoy torni in chiaro è stato **visto** per il Verificatore (ticket #75, punto 3); per `extProc` è **[DEDOTTO]**.
- Un `Backend` cancellato invece è un errore ([#L106-L109](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/backendtlspolicy.go#L106-L109)) **[CODICE]**.
- Una CA che manca è un errore di traduzione. Con `failOpen` il filtro sparisce dalla rotta, senza la rotta risponde 500 ([envoyextensionpolicy.go#L1143-L1180](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/envoyextensionpolicy.go#L1143-L1180)) **[CODICE]**.
- Un errore durante la chiamata, come un certificato scaduto, segue la stessa regola: con `failOpen` si va avanti ([ext_proc.cc#L2066-L2092](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/http/ext_proc/ext_proc.cc#L2066-L2092)) **[CODICE]**.
- Rinnovo e cambio di CA sul Verificatore non hanno rifiutato nessuno per il TLS (ticket #75, punto 3). Qui il meccanismo è lo stesso **[DEDOTTO]**.

### 4.4 Lo stesso certificato del Verificatore?

- Il nome controllato si può scegliere: `hostname` nella `BackendTLSPolicy`, `verifySubjectAltNames` nell'`AgentgatewayBackend`. Un certificato solo può quindi servire a entrambi, anche con il solo nome del Verificatore **[DEDOTTO]**.
- **Contro.** Il ricevitore di oggi è nel pannello. Con un certificato solo, il pannello avrebbe la chiave privata del Verificatore, e un guasto nel rinnovo fermerebbe insieme registrazioni e API Protette **[DEDOTTO]**.
- Una CA e due certificati evitano entrambe le cose, tranne la scadenza della CA. Serve un permesso su un `Secret` in più, mentre la [decisione del ticket #73](https://github.com/mattia33011/varcogateway/issues/73) ne prevede uno solo.
- Quella decisione dice anche che con agentgateway questo certificato non c'è: con le registrazioni cifrate ci sarebbe, ma solo se la registrazione è accesa.
- Se l'Operatore porta un `Secret` suo, deve coprire anche il nome del ricevitore, o indicarne un secondo **[DEDOTTO]**.

### 4.5 Rifiutare chi non è il Gateway

| | agentgateway | Envoy Gateway |
|---|---|---|
| Segreto nell'indirizzo | **C'è già**; con il TLS non si legge più dalla rete | No: `extProc` è gRPC e il percorso è fisso |
| Segreto in un header | Sì, `policies.auth` nel Backend | No: nessun campo per i metadati gRPC |
| Certificato client | Sì, `mtlsCertificateRef` nel Backend | Solo dal `Gateway` o dall'`EnvoyProxy`, o con `Backend` |
| Segreto dentro la copia | Non serve | Forse, vedi sotto |
| `NetworkPolicy` | Sì, se la rete del cluster le applica | Come a sinistra |

- agentgateway: `auth` accetta una chiave o un `Secret` ([agentgateway_policy_types.go#L1747-L1760](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L1747-L1760)) **[CODICE]**.
- Envoy Gateway non imposta metadati sulla chiamata a `extProc` ([extproc.go#L99-L170](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/extproc.go#L99-L170)) **[CODICE]**. Il certificato client dell'`EnvoyProxy` vale per tutti i backend e i servizi esterni con TLS ([envoyproxy_types.go#L390-L402](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/envoyproxy_types.go#L390-L402)) **[DOC]**; quello del `Gateway` prevale ([contexts.go#L56-L78](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/contexts.go#L56-L78)) **[CODICE]**.
- **Segreto dentro la copia, su Envoy Gateway.** `extProc` può mandare l'attributo `xds.route_metadata`: il campo lo ammette ([ext_proc_types.go#L41-L42](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/ext_proc_types.go#L41-L42)). Le annotazioni `gateway.envoyproxy.io/…` della rotta entrano nei metadati ([route.go#L2378-L2434](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/route.go#L2378-L2434)) **[CODICE]**. Varco potrebbe quindi mettere un segreto in un'annotazione della sua `HTTPRoute` e il ricevitore scartare le copie che non lo portano **[DEDOTTO]**. Lo leggerebbe chiunque può leggere quella rotta, e senza TLS anche chi ascolta la rete.
- `x-varco-pass` non basta: manca nelle API Pubbliche e nelle chiamate rifiutate con 401 **[DEDOTTO]**.

Un segreto o un certificato client provano **chi invia**. Non impediscono al proxy di inviare in chiaro.

## 5. Raccomandazione (non una decisione)

1. **agentgateway: la strada A**, con Backend e CA nel namespace di Varco. È l'unica con la CA di Varco che non può tornare in chiaro per una cancellazione. Il percorso segreto resta e, cifrato, basta a riconoscere il Gateway.
2. **Envoy Gateway: la strada A**, perché non chiede nulla all'Operatore. La `BackendTLSPolicy` va scritta e `Accepted` **prima** della policy di registrazione, e sorvegliata: se sparisce, Varco toglie subito la registrazione, invece di limitarsi a riscriverla. La finestra resta breve, non nulla.
3. **Una CA di Varco e un certificato per servizio**, creati se c'è il Verificatore **o** se la registrazione è accesa.
4. Certificato client su Envoy Gateway: solo documentato, per chi lo vuole.

## 6. Che cosa può dire solo un cluster

Con un ricevitore TLS e una cattura di rete sul suo Pod, un'API registrata e una no, 100 richieste al secondo.

1. **agentgateway, strada A.** Le copie arrivano, con percorso segreto e Backend in un altro namespace; nella cattura non si legge nulla.
2. **agentgateway, cancellazioni.** Durante la registrazione cancellare l'`AgentgatewayBackend`, poi la sua CA. Atteso: nessun byte in chiaro, nessuna chiamata rifiutata, copie perse. Rimettere le risorse: le copie riprendono da sole?
3. **agentgateway, strada B.** Cancellare la `BackendTLSPolicy`. Atteso: il lotto seguente parte in chiaro. Conferma il motivo per scartarla.
4. **Envoy Gateway.** Cancellare la `BackendTLSPolicy`: quanti byte escono in chiaro, che cosa contengono e per quanto tempo, finché Varco reagisce.
5. **Rinnovo su entrambi.** Certificato nuovo con la stessa CA, poi seconda CA, poi via la prima. Atteso: nessuna copia persa. Poi certificato scaduto e di un altro nome: nessuna chiamata rifiutata.
6. **Envoy Gateway, listener.** Se la CA manca e `failOpen` toglie il filtro, il listener cambia e taglia i WebSocket? La policy permanente del ticket #75 lo evita?
7. **Envoy Gateway, segreto nell'annotazione.** `xds.route_metadata` arriva, anche per i 401? Si legge in modo stabile?
8. **Costo.** Memoria e CPU del proxy e del ricevitore, con e senza TLS, con corpi grandi.

## 7. Non trovato

- Un'opzione, su uno dei due Gateway, che rifiuti l'invio quando il TLS non è configurato.
- Un avviso ufficiale sul ritorno in chiaro quando la `BackendTLSPolicy` è cancellata.
