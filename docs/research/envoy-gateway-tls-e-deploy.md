# Envoy Gateway: la Chiave in chiaro e le richieste rifiutate a un Deploy

Ricerca per la [issue 67](https://github.com/mattia33011/varcogateway/issues/67); la decisione è nella [issue 73](https://github.com/mattia33011/varcogateway/issues/73). Data: 2026-12-25.

**Metodo.** Solo fonti primarie: sorgente di Envoy Gateway `v1.10.1`, che installa Envoy `v1.40.2` ([shared_types.go#L30](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/shared_types.go#L30)), sorgente e documentazione di quell'Envoy, documentazione di Gateway API, Kubernetes e Helm. **Nulla è stato provato su un cluster per questa ricerca**; le misure citate vengono da [envoy-gateway.md, sezione 10](envoy-gateway.md#10-provato-sul-cluster).

Ogni fatto porta la sua origine: **[DOC]** documentato, **[CODICE]** letto nel sorgente, **[DEDOTTO]** ricavato e non verificato.

## 1. Risposte

### La Chiave in chiaro

- **Si può cifrare?** Sì. Una `BackendTLSPolicy` sul `Service` del Verificatore vale anche per `extAuth` **[DOC, CODICE]**. Non serve toccare la configurazione di Envoy Gateway. `Backend` farebbe lo stesso, ma va abilitato dall'Operatore.
- **Quale CA?** Una propria, in un `ConfigMap` o `Secret` **dello stesso namespace** della policy, che deve stare in quello del `Service`: quello di Varco **[CODICE]**.
- **Chi fa il certificato senza cert-manager?** Nessun componente di serie sulle versioni di Kubernetes supportate da Envoy Gateway 1.10. Restano il chart, il controller, il Verificatore o l'Operatore (tabella in 2.1).
- **Che cosa succede al rinnovo?** Se cambia solo il certificato, firmato dalla stessa CA, nulla nel proxy: vale per le connessioni nuove, quelle aperte continuano **[DEDOTTO]**. Se cambia la CA serve un periodo con entrambe. Un certificato scaduto o una CA sbagliata **chiudono** le API Protette, non le aprono **[DEDOTTO]**.
- **Si può mandare solo l'hash?** Non con ciò che Envoy Gateway offre di serie. Servirebbe codice nel proxy (Lua, Wasm, modulo dinamico) prima di `ext_authz`, e per l'ordine dei filtri la configurazione dell'Operatore.

### Il 500 o 503

- **Che cosa fa sostituire il listener?** Il filtro `ext_authz`: Envoy Gateway ne crea **uno per ogni `SecurityPolicy`**, con il nome della policy e dentro il suo `pathOverride`, e lo mette nel listener **[CODICE]**. Varco scrive una policy per rotta, quindi ogni rotta Protetta nuova o tolta cambia il listener. La rotta contiene solo l'accensione del filtro.
- **Perché il rifiuto?** Una connessione rimasta sul listener vecchio vede la rotta nuova, ma non ha il suo filtro: nessuno aggiunge l'header, il cancello resta chiuso, il Verificatore risponde 503 **[DEDOTTO, coerente con le misure]**. **L'origine del 500 non è stata trovata** (sezione 3.4).
- **Un Deploy può cambiare solo le rotte?** Sì, se le rotte **condividono la stessa policy**, quindi lo stesso filtro. Il cancello resta com'è, e con lui la garanzia: senza Chiave non si passa neanche da una connessione vecchia. Due modi, in 2.2.
- **Un retry o uno svuotamento più lungo?** Il retry del proxy no: ripete verso la stessa destinazione, sullo stesso listener. Quello del client sì, su una connessione nuova. Uno svuotamento più lungo **peggiora**; uno più corto aiuta, ma tronca le richieste lunghe ed è dell'Operatore.

## 2. Opzioni

### 2.1 La Chiave in chiaro

| Opzione | Conseguenze |
|---|---|
| **A. Lasciare HTTP** e documentarlo | Nessun lavoro. Chi legge il traffico tra nodi legge le Chiavi. Una rete cifrata (CNI, mesh) è una scelta dell'Operatore |
| **B. TLS con `BackendTLSPolicy`** | Cifra la Chiave e `x-varco-pass`. Un tipo di risorsa in più, certificato e CA da gestire, una nuova causa di chiusura totale (scadenza). La CRD è nel canale standard dalla Gateway API 1.4 |
| **C. TLS con `Backend.spec.tls`** | Come B, ma richiede `enableBackend` nella configurazione dell'Operatore. Nessun vantaggio qui |
| **D. Mandare l'hash** con Lua | Richiede `enableLua`, spento di serie, e `EnvoyProxy.spec.filterOrder`. SHA-256 non è tra le funzioni offerte agli script: va scritto in Lua. Un filtro in più a ogni richiesta. L'hash catturato non apre il Gateway, che ne rifarebbe l'hash **[DEDOTTO]** |
| **E. Far controllare la Chiave al proxy** | `apiKeyAuth` vuole il testo in chiaro (già scartata, ADR 0007). `basicAuth` confronta hash, ma SHA-1 e con schema `Basic`: Chiavi e applicazioni da rifare |

Per B, chi fa il certificato:

| Chi | Rinnovo | Conseguenze |
|---|---|---|
| **1. Il chart** (`genCA`, `genSignedCert`, `lookup`) | Solo a un `helm upgrade` | Nessun permesso nuovo. `lookup` non vede il cluster con `helm template`: chi installa così (Argo CD) avrebbe una CA nuova a ogni confronto. La chiave privata resta anche nel `Secret` della release. O dura anni, o scade |
| **2. Il controller di Varco** | Da solo, molto prima della scadenza | Varco oggi non ha permessi sui `Secret`: servirebbero `get` e `update` su **un nome**, con il `Secret` creato vuoto dal chart, perché `create` non si limita per nome. Col pannello spento il rinnovo si ferma: la durata residua è il tempo che può restare spento |
| **3. Ogni replica del Verificatore**, in memoria | A ogni avvio, o a tempo | Nessuna chiave privata nel cluster. Ma il Verificatore dovrebbe scrivere la propria CA in un `ConfigMap` (oggi non scrive nulla), e non sa quando Envoy l'ha ricevuta: essere pronto troppo presto dà 503 |
| **4. L'Operatore**, con un `Secret` indicato nei valori | Suo (cert-manager o altro) | Come il Certificato dell'host. Da solo lascia HTTP a chi non lo fornisce; si combina con 1 o 2 |
| **5. Kubernetes** (`kubernetes.io/service-serving`) | Automatico, massimo 1 giorno | È ciò che servirebbe, ma è alpha e spento dalla 1.38; Envoy Gateway 1.10 supporta 1.34-1.37. Da riguardare in futuro |

### 2.2 Il rifiuto a un Deploy

| Opzione | Che cosa toglie | Conseguenze |
|---|---|---|
| **A. Lasciare com'è** | Nulla | Su HTTP/1.1 al più una richiesta per connessione aperta prima, solo verso la rotta nuova. Le altre API non se ne accorgono (provato) |
| **B. Una policy per API**, con le due rotte (attuale e di riserva) in `targetRefs`, e `pathOverride` e valore del cancello per API | Il rifiuto al **cambio di indirizzo**, se il nuovo host usa lo stesso listener (stesso host, o altro host in HTTP sulla stessa porta) | Cambio piccolo: il Verificatore resta com'è, con le Chiavi per API. Il nome di una rotta che non esiste è ignorato, quindi si possono citare sempre entrambe. Restano il primo Deploy, il passaggio da Pubblica a Protetta e lo spostamento a un host HTTPS. CORS andrebbe nella rotta, o vale per entrambe le versioni. Un passaggio che cambia insieme indirizzo e protezione non può condividere |
| **C. Una policy per tutte**, sui `ListenerSet` (`targetSelectors`), più una **rotta segnaposto** che tiene il filtro nel listener | Il rifiuto a **ogni Deploy**, salvo la creazione di un host HTTPS | Cambio grande. `pathOverride` non può più dire la rotta: il Verificatore la ricava da `Host` e percorso. Se sbaglia rotta restituisce il valore di un altro cancello, che non apre: **sbaglia chiudendo**. Sostituisce la riserva `Deny`: una rotta altrui nel `ListenerSet`, senza cancello, passerebbe con una Chiave valida per quell'indirizzo (oggi 403), mai senza. Un errore nella policy chiude tutte le API insieme. CORS va nella rotta |
| **D. Come C, in gRPC** con `includeRouteMetadata` | Come C | Il Verificatore riceve il nome della `HTTPRoute` invece di ricavarlo. gRPC era già scartato (ADR 0007) |
| **E. Prima la policy, poi la rotta con un'attesa** | Poco | Non basta: una rotta che ancora non esiste non mette filtri nel listener. Con una segnaposto per API sì, ma ogni Deploy cambierebbe il listener due volte e durerebbe quanto lo svuotamento |
| **F. Dire al client di riprovare** | Nasconde, non toglie | `503` con `Retry-After`, o `421`, che permette di ripetere su un'altra connessione anche un `POST`. Dipende dal client |
| **G. Svuotamento più corto** | Riduce le connessioni inattive esposte | È `EnvoyProxy.spec.shutdown.drainTimeout`, dell'Operatore. Vale anche allo spegnimento del proxy, e a fine tempo tronca richieste lunghe e flussi |

In B, C e D il cancello **resta**: serve per le connessioni aperte prima che il filtro condiviso esista, e se qualcuno cancella la policy.

**Raccomandazione (di chi ha fatto la ricerca, non una decisione).** Per la Chiave: B, con il certificato fatto dal controller (2) e un `Secret` dell'Operatore come alternativa (4); CA di lunga durata e certificato breve, così il rinnovo non tocca Envoy. Per il Deploy: B, che toglie il caso misurato con poco cambiamento; C solo se una prova mostra che il primo Deploy conta. Tutte e due dopo le prove della sezione 4.

## 3. Prove

### 3.1 TLS verso `extAuth`

- Il TLS è applicato anche ai servizi esterni di una policy, `extAuth` compreso: `processExtServiceDestination` chiama la stessa funzione delle rotte ([ext_service.go#L143-L169](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/ext_service.go#L143-L169)) **[CODICE]**. La guida ufficiale lo fa con un servizio gRPC, una `BackendTLSPolicy` e una CA in un `ConfigMap`, e dice che il TLS è facoltativo ma consigliato, per HTTP e gRPC ([ext-auth](https://gateway.envoyproxy.io/docs/tasks/security/ext-auth/)) **[DOC]**.
- La policy è cercata nel namespace del backend, e una per porta (`sectionName`) prevale su quella per l'intero `Service` ([backendtlspolicy.go#L510-L531](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/backendtlspolicy.go#L510-L531)) **[CODICE]**. Si può quindi aggiungere una porta TLS accanto a quella HTTP e passare dall'una all'altra **[DEDOTTO]**.
- CA: `ConfigMap`, `Secret`, `ClusterTrustBundle`; più riferimenti sono concatenati ([#L615-L730](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/backendtlspolicy.go#L615-L730)). Il namespace è sempre quello della policy ([#L575-L583](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/backendtlspolicy.go#L575-L583)) **[CODICE]**. Solo i `Secret` di tipo SDS richiedono un'opzione dell'Operatore.
- `hostname` fa da SNI, ed è il nome DNS richiesto nel certificato se non ci sono `subjectAltNames` ([translator.go#L1652-L1666](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/translator.go#L1652-L1666)) **[CODICE]**.
- CA mancante o non valida: la policy TLS è `Accepted=False`, `extAuth` dà errore e le rotte rispondono 500 ([backendtlspolicy.go#L348-L379](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/backendtlspolicy.go#L348-L379), [securitypolicy.go#L1545-L1555](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/securitypolicy.go#L1545-L1555)) **[CODICE]**. Quindi prima la CA, poi la policy TLS, poi la porta nella `SecurityPolicy`.
- **Se la `BackendTLSPolicy` non c'è, Envoy parla HTTP** e senza avviso; lo stesso se manca la CRD, saltata con una riga di log ([controller.go#L3099-L3106](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/provider/kubernetes/controller.go#L3099-L3106)) **[CODICE]**. Su una porta solo TLS la richiesta fallisce, ma la Chiave è già partita in chiaro **[DEDOTTO]**: Varco dovrebbe controllare che la policy ci sia e sia accettata.
- Tra due `BackendTLSPolicy` sullo stesso bersaglio vince la più vecchia ([#L488-L508](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/backendtlspolicy.go#L488-L508)) **[CODICE]**: una altrui sarebbe da trattare come conflitto **[DEDOTTO]**.

### 3.2 Rinnovo

- La CA arriva a Envoy come segreto SDS, con il nome della policy ([translator.go#L1615-L1641](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/translator.go#L1615-L1641)). Un cambio del `ConfigMap` fa ripartire la traduzione ([predicates.go#L1051-L1066](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/provider/kubernetes/predicates.go#L1051-L1066)). Envoy rifà il contesto TLS, che usa solo per i socket nuovi ([client_ssl_socket.cc#L56-L98](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/tls/client_ssl_socket.cc#L56-L98)) **[CODICE]**. Né il cluster né il listener cambiano **[DEDOTTO]**.
- Ordine per cambiare CA: vecchia e nuova insieme, attesa, certificato nuovo, poi via la vecchia **[DEDOTTO]**.
- Il Verificatore può rileggere il file a ogni handshake (`tls.Config.GetCertificate` di Go), senza riavvio. Kubernetes aggiorna i `Secret` montati con ritardo, e mai quelli montati con `subPath` ([Secret](https://kubernetes.io/docs/concepts/configuration/secret/#using-secrets-as-files-from-a-pod)) **[DOC]**.
- `lookup` di Helm non contatta il cluster con `helm template` né con `--dry-run` semplice ([Helm](https://helm.sh/docs/chart_template_guide/functions_and_pipelines/#using-the-lookup-function)). Argo CD usa `helm template`, e un valore casuale risulta sempre diverso ([Argo CD](https://argo-cd.readthedocs.io/en/stable/user-guide/helm/#random-data)) **[DOC]**.
- RBAC non limita `create` per nome ([RBAC](https://kubernetes.io/docs/reference/access-authn-authz/rbac/#referring-to-resources)) **[DOC]**.
- Il firmatario `kubernetes.io/service-serving` è dietro `KubeServingCertificatesSigner`, alpha dalla 1.38 ([firmatari](https://kubernetes.io/docs/reference/access-authn-authz/certificate-signing-requests/), [versioni di Envoy Gateway](https://gateway.envoyproxy.io/news/releases/matrix/)) **[DOC]**.

### 3.3 L'hash al posto della Chiave

- `Authorization` è **sempre** inclusa verso un servizio HTTP ([ext_auth_types.go#L26-L37](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/ext_auth_types.go#L26-L37), [check_request_utils.cc#L305-L320](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/common/ext_authz/check_request_utils.cc#L305-L320)) **[DOC, CODICE]**.
- Lua viene dopo `ext_authz` nell'ordine di serie ([httpfilters.go#L117-L138](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/httpfilters.go#L117-L138)) ed è spento ([envoygateway_types.go#L472-L478](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/envoygateway_types.go#L472-L478)). Tra le sue funzioni ci sono base64 e la verifica di firme, non un digest ([lua_filter.h#L253-L275](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/http/lua/lua_filter.h#L253-L275)) **[CODICE]**.
- `basicAuth` accetta solo `{SHA}` di htpasswd ([basic_auth_types.go#L22-L23](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/basic_auth_types.go#L22-L23)) **[DOC]**.

### 3.4 Che cosa va nel listener e che cosa nelle rotte

| Cosa | Dove | Fonte |
|---|---|---|
| `ext_authz`: indirizzo, `pathOverride`, header, timeout | Listener, un filtro spento per **nome di policy** | [extauth.go#L37-L98](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/extauth.go#L37-L98), [helpers.go#L1228-L1233](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/helpers.go#L1228-L1233) |
| Accensione di `ext_authz` | Rotta | [extauth.go#L291-L315](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/extauth.go#L291-L315) |
| CORS, RBAC, limite locale | Filtro vuoto nel listener alla **prima** rotta che lo usa, e via con l'ultima; valori nella rotta | [cors.go#L34-L67](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/cors.go#L34-L67), [authorization.go#L49-L82](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/authorization.go#L49-L82), [local_ratelimit.go#L48-L92](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/local_ratelimit.go#L48-L92) |
| Percorsi, cancello, riscritture, destinazioni | Rotta (RDS) | [listener.go#L381-L387](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/listener.go#L381-L387) |

Tutto **[CODICE]**. Conseguenze:

- Gli host HTTP della stessa porta condividono una sola catena di filtri, quella predefinita; ogni host HTTPS ha la sua ([listener.go#L340-L349](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/listener.go#L340-L349), [#L570-L578](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/listener.go#L570-L578)) **[CODICE]**.
- **HTTP e HTTPS si comportano in modo diverso.** Se cambia solo una catena, Envoy svuota solo le connessioni di quella ([LDS](https://www.envoyproxy.io/docs/envoy/v1.40.2/configuration/listeners/lds)) **[DOC]**. Ma questa via è esclusa quando `filter_chains` è vuoto ([listener_impl.cc#L1219-L1224](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/listener_manager/listener_impl.cc#L1219-L1224)) **[CODICE]**, ed è il caso dell'HTTP di Envoy Gateway, che usa solo la catena predefinita: lì si sostituisce tutto il listener della porta; in HTTPS si svuotano solo le connessioni dell'host toccato **[DEDOTTO]**.
- Una policy condivisa dà un filtro solo ([extauth.go#L57-L62](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/extauth.go#L57-L62)). Un bersaglio che non esiste è saltato ([securitypolicy.go#L453-L460](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/securitypolicy.go#L453-L460)). Una policy su un `ListenerSet` vale per ogni rotta che non ne ha una sua ([#L1775-L1797](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/securitypolicy.go#L1775-L1797)), e i selettori accettano i `ListenerSet` ([#L248-L271](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/securitypolicy.go#L248-L271)) **[CODICE]**.
- Senza rotte non c'è filtro, perché si scorrono le rotte ([extauth.go#L52-L55](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/extauth.go#L52-L55)) **[CODICE]**: da qui la segnaposto di C.
- `mergeType` con `contextExtensions` per rotta **non** aiuta: se la policy della rotta contiene `extAuth`, il filtro prende il suo nome ([securitypolicy.go#L3327-L3329](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/securitypolicy.go#L3327-L3329), [#L3736-L3738](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/securitypolicy.go#L3736-L3738)) **[CODICE]**. Inoltre valgono solo con gRPC ([ext_authz.proto#L668-L670](https://github.com/envoyproxy/envoy/blob/v1.40.2/api/envoy/extensions/filters/http/ext_authz/v3/ext_authz.proto#L668-L670)) **[DOC]**.
- CORS si può mettere nella `HTTPRoute`, senza policy ([route.go#L1377-L1379](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/route.go#L1377-L1379)) **[CODICE]**.
- Il servizio HTTP riceve l'`Host` originale, e con `path` al posto di `pathOverride` il percorso originale dopo un prefisso ([ext_authz_http_impl.cc#L327-L346](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/common/ext_authz/ext_authz_http_impl.cc#L327-L346)) **[CODICE]**. Comprende la query: il Verificatore la vedrebbe, oggi no **[DEDOTTO]**.

### 3.5 Le connessioni aperte

- Una connessione resta legata alla sua catena di filtri. Le rotte invece sono lette a ogni richiesta dall'ultima versione ricevuta ([conn_manager_impl.cc#L1596-L1607](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/http/conn_manager_impl.cc#L1596-L1607)). I filtri sono creati scorrendo quelli **del listener**: se una rotta ne accende uno che lì non c'è, non succede nulla ([filter_chain_helper.cc#L18-L34](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/http/filter_chain_helper.cc#L18-L34)) **[CODICE]**. È la finestra di 10.1. Con un filtro condiviso già presente, la connessione vecchia lo trova e risponde 401 **[DEDOTTO]**.
- Envoy Gateway avvia Envoy con `--drain-strategy immediate` e `--drain-time-s 60` ([proxy_args.go#L73-L94](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/infrastructure/common/proxy_args.go#L73-L94)): la prima risposta dopo il cambio porta già `connection: close` ([drain_close_util.cc#L37-L40](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/network/drain_close_util.cc#L37-L40), [conn_manager_impl.cc#L2168-L2177](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/http/conn_manager_impl.cc#L2168-L2177)) **[CODICE]**. In HTTP/1.1, quindi, una sola richiesta per connessione è esposta. In HTTP/2 possono essere di più, fino alla fine dell'avviso di chiusura **[DEDOTTO, mai misurato]**.
- Le connessioni inattive vengono chiuse nell'ultimo terzo dello svuotamento, e tutto ciò che resta alla fine ([draining](https://www.envoyproxy.io/docs/envoy/v1.40.2/intro/arch_overview/operations/draining)) **[DOC]**.
- **Un'altra finestra, indipendente dal listener.** Envoy Gateway manda i cluster prima delle rotte ([ordine](https://github.com/envoyproxy/go-control-plane/blob/fc8912c55e305211b7f7faae32f972e304d3ada6/pkg/cache/types/types.go#L45-L58)), e Envoy toglie subito quelli cancellati ([cds_api_helper.cc#L80-L86](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/upstream/cds_api_helper.cc#L80-L86)) **[CODICE]**. Quando si toglie il vecchio indirizzo, per un istante la sua rotta può puntare a un cluster che non c'è più: 503, anche su una connessione nuova **[DEDOTTO]**. Una policy condivisa lo evita per il cluster del Verificatore, non per quello del Backend.
- **Il 500.** Envoy Gateway lo scrive nella rotta quando la policy o la destinazione hanno un errore ([securitypolicy.go#L1545-L1555](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/securitypolicy.go#L1545-L1555)), o per un cluster assente nelle sole destinazioni pesate ([route.go#L406-L417](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/route.go#L406-L417)) **[CODICE]**. Quale dei casi avvenga al cambio di indirizzo **non è stato trovato**: se è una traduzione intermedia con un errore, B e C non lo tolgono.
- `421`: il client può ripetere la richiesta su un'altra connessione, qualunque sia il metodo; un proxy non deve generarlo ([RFC 9110](https://www.rfc-editor.org/rfc/rfc9110#section-15.5.20)) **[DOC]**. Se il Verificatore conti come origine è un'interpretazione.

## 4. Che cosa può dire solo un cluster

Su k3d, con `IMPLEMENTATION=envoy-gateway dev/cluster/e2e.sh` come base. Per ogni prova: contatori `listener_manager.listener_modified` e `listener_in_place_updated` dall'admin di Envoy, prima e dopo, e log di accesso con `response_code_details`, `response_flags` e nome della rotta.

1. **Da dove viene il 500.** `TestAValidKeyIsNeverRefusedWhileTheAddressChanges` com'è oggi, 50 cambi. Per ogni 500 e 503 leggere `response_code_details` (`direct_response`, `cluster_not_found`, `ext_authz_error`, `via_upstream`) e cercare nel log di Envoy Gateway `setting 500 direct response`. **Va fatta per prima**: decide se B e C bastano.
2. **HTTP contro HTTPS.** Due host HTTPS e due HTTP; Deploy di un'API su uno. Atteso: in HTTPS sale `listener_in_place_updated` e una connessione inattiva verso l'altro host resta aperta oltre 60 secondi; in HTTP no.
3. **Policy per API (B).** Scrivere a mano una `SecurityPolicy` con due `targetRefs`, creare la seconda rotta, togliere la prima. Atteso: `listener_modified` fermo e nessun 5xx su 200 connessioni aperte prima, ciascuna usata una volta. Ripetere con HTTP/2.
4. **Policy per tutte (C).** `ListenerSet` con `extAuth` e la segnaposto; poi 10 rotte nuove. Atteso: `listener_modified` fermo. Su 140 connessioni aperte **prima** della segnaposto e 140 **dopo**, senza Chiave: mai 200; 503 le prime, 401 le seconde. Poi cancellare a forza la policy: mai 200.
5. **TLS.** Verificatore con porta TLS, CA in un `ConfigMap`, `BackendTLSPolicy` con `sectionName`; carico costante con una Chiave valida. Nell'ordine: passare la `SecurityPolicy` alla porta TLS; rinnovare il certificato; aggiungere una seconda CA e cambiare firmatario; togliere la prima. Atteso: nessun 5xx. Poi certificato scaduto, CA sbagliata, `ConfigMap` cancellato, `BackendTLSPolicy` cancellata: mai 200 senza Chiave, e annotare che cosa riceve chi ha una Chiave valida. Con `tcpdump` sul Verificatore controllare che la Chiave non si legga, anche nell'ultimo caso.
6. **Costo del TLS.** Latenza p50 e p99 con e senza, con connessioni riusate e dopo un riavvio del Verificatore.
