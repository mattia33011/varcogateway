# Envoy Gateway: una policy sola per tutte le API Protette

Ricerca per la [issue 80](https://github.com/mattia33011/varcogateway/issues/80); serve alla [issue 77](https://github.com/mattia33011/varcogateway/issues/77), e la decisione è nella [issue 85](https://github.com/mattia33011/varcogateway/issues/85). Data: 2026-12-26.

**Metodo.** Codice di Varco su `main` (`9ac1f71`), sorgente e documentazione di Envoy Gateway `v1.10.1` e di Envoy `v1.40.2`, la versione che installa ([shared_types.go#L30](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/shared_types.go#L30)). **Nulla è stato provato su un cluster per questa ricerca**; le misure citate vengono dalla [issue 75](https://github.com/mattia33011/varcogateway/issues/75).

**[CODICE]** letto nel sorgente, **[DOC]** documentato, **[DEDOTTO]** ricavato e non verificato.

## 1. Risposte

1. **Il listener resta fermo?** Sì, se la policy è la stessa e se una **rotta segnaposto** la tiene sempre in uso. Envoy Gateway mette nel listener un filtro per nome di policy, non per rotta **[CODICE]**. Un'API in più o in meno cambia allora solo le rotte **[DEDOTTO]**. Senza segnaposto, la prima API Protetta e l'ultima lo cambiano ancora.
2. **Come sa il Verificatore quale API è chiesta?** Tre modi reggono: il **nome della rotta** mandato da Envoy (solo in gRPC), `Host` e percorso, oppure nessuno, cioè il Verificatore dice **tutte** le API che la Chiave apre. Il primo è l'unico che non dipende da ciò che scrive il chiamante. Nessuno dei tre apre un'API se sbaglia, **purché il valore del cancello resti diverso per ogni rotta**.
3. **Le Pubbliche e la chiusura?** Se la policy sceglie le rotte per etichetta, una Pubblica non ha l'etichetta e tiene la sua policy di oggi. La riserva `Deny` sull'host resta. Una rotta Protetta nasce chiusa per il cancello, come oggi.
4. **Che altro sostituisce il listener?** La prima e l'ultima API con CORS, con un limite di richieste o Pubblica; l'host che dà il nome al listener, se tolto; e il **Verificatore senza repliche pronte**, che non era noto. La stessa segnaposto copre i primi tre. Il rinnovo di un certificato non lo cambia.
5. **Quanto costa un errore?** Con una policy per API ne chiude una; con una sola le chiude tutte insieme. **Chiude, non apre**: per aprire deve sbagliare anche il cancello, che resta uno per rotta.

## 2. I modi

Sono due scelte indipendenti: a che cosa si attacca la policy, e come si riconosce l'API.

### 2.1 A che cosa si attacca

| Modo | Listener fermo | API Pubbliche e riserva `Deny` | Come potrebbe aprire |
|---|---|---|---|
| **Oggi: una per rotta** | No | Come oggi | Il cancello chiude |
| **A. Una sulle rotte, per etichetta** (`targetSelectors` su `HTTPRoute`) | Sì, con la segnaposto | Restano come oggi. Una rotta senza etichetta trova `Deny`: 403 | Non trovato. Etichetta tolta o messa per errore: 403, o una Pubblica che chiede la Chiave |
| **B. Una sui `ListenerSet`** | Sì, con la segnaposto | La Pubblica ha una policy sua, che la sostituisce. La riserva `Deny` **si perde** | Una rotta **altrui** nel `ListenerSet`, senza cancello, passa se il Verificatore dice sì. Mai senza Chiave |
| **C. Come B, più una policy per rotta che si fonde** (`mergeType`) | Sì, se quella della rotta non contiene `extAuth` | `Deny` nella madre, `Allow` nella figlia: la riserva resta, e CORS può restare nella policy | Tolta la madre, la figlia da sola dice `Allow`: chiude solo il cancello |
| **D. Una sul `Gateway`** | Sì | Vale anche per le rotte degli altri | Scartata: chiede la Chiave a chi non è di Varco, e va scritta fuori dal suo namespace |

In A, B e C una sola policy per `Gateway` è meglio di una per host. Su HTTP gli host della porta condividono i filtri, e una policy per host ne aggiungerebbe uno a ogni host nuovo. Su HTTPS non c'è differenza, perché ogni host ha i suoi.

### 2.2 Come si riconosce l'API

| Modo | Di chi ci si fida | Se sbaglia | Prezzo |
|---|---|---|---|
| **1. Nome della rotta**, `includeRouteMetadata` | Della configurazione di Envoy, non del chiamante | Nome assente o sconosciuto: il Verificatore rifiuta | Solo gRPC, scartato nell'[ADR 0007](../adr/0007-verificatore-per-envoy-gateway.md) perché non dava vantaggi. Dipendenze nuove. Il Verificatore vede percorso e query |
| **2. `Host` e percorso**, con `path` al posto di `pathOverride` | Del chiamante, ma è ciò su cui Envoy sceglie la rotta | Risponde con il valore di un'altra API: il cancello non si apre, 503 con una Chiave valida | Rifà la scelta di Envoy (prefissi, porta, maiuscole). Lo stesso host su due `Gateway` è ambiguo: serve un `path` diverso per `Gateway`. Vede la query |
| **3. Tutte le API della Chiave** in un solo header, e un'espressione regolare nel cancello | Di nessuno: decide la rotta | Una Chiave valida altrove trova il cancello chiuso | Riceve 503 invece di 401, salvo distinguerlo nella regola di rifiuto. Circa 41 byte per API. **Non può contare le richieste per API**, che è la via scelta per il limite condiviso |
| **4. Un header scritto dalla rotta** | - | - | **Non esiste**: quelli della `HTTPRoute` sono aggiunti dopo il filtro |
| **5. `contextExtensions` per rotta** | - | - | Solo gRPC, e ridà un filtro per rotta |
| **6. `EnvoyPatchPolicy`** | Della configurazione | Dipende dai nomi interni di Envoy Gateway | Va abilitata dall'Operatore, e Varco la tratta da conflitto |

**La regola che tiene chiuso, in tutti i modi**: un valore del cancello **per rotta**, letto dallo stesso `ConfigMap` da cui si leggono le Chiavi. Così chi sbaglia rotta sbaglia anche valore. **Un valore unico per tutte le API aprirebbe**: con il modo 2, basta un errore nel riconoscere l'API perché la Chiave di una apra l'altra.

**Raccomandazione (di chi ha fatto la ricerca, non una decisione).** A con 1, e la segnaposto della sezione 3.3. A conserva la riserva e le Pubbliche; 1 toglie la domanda su che cosa credere al chiamante e lascia contare per API. Se gRPC non si vuole, A con 2: più codice da tenere uguale a Envoy, ma sbaglia chiudendo. Prima di scegliere servono le prove 1, 2 e 3.

## 3. Prove lette

### 3.1 Il filtro e la policy

- Un filtro per nome, saltato se c'è già ([extauth.go#L52-L62](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/extauth.go#L52-L62)). Il nome è quello della policy ([securitypolicy.go#L3327-L3329](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/securitypolicy.go#L3327-L3329)). Nella rotta c'è solo l'accensione ([extauth.go#L291-L315](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/extauth.go#L291-L315)) **[CODICE]**. Con due rotte e una policy il listener è rimasto fermo per 8 cambi ([issue 75, prova 2](https://github.com/mattia33011/varcogateway/issues/75)).
- I filtri si cercano **nelle rotte**: nessuna rotta con la policy, nessun filtro ([extauth.go#L52-L55](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/extauth.go#L52-L55)) **[CODICE]**. Da qui la segnaposto.
- `targetSelectors` sceglie per etichetta, di serie nel solo namespace della policy ([policy_helpers.go#L46-L78](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/policy_helpers.go#L46-L78)). Il cambio di un'etichetta fa ripartire la traduzione ([predicates.go#L1256-L1260](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/provider/kubernetes/predicates.go#L1256-L1260)) **[CODICE]**.
- Una policy sulla rotta prevale su quella del `ListenerSet`, che salta le rotte già servite ([securitypolicy.go#L1777-L1781](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/securitypolicy.go#L1777-L1781)) **[CODICE]**. Scelta per etichetta o per nome è lo stesso **[DEDOTTO]**.
- Due policy sulla stessa rotta: la seconda è `Conflicted` ([securitypolicy.go#L1229-L1240](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/securitypolicy.go#L1229-L1240)) **[CODICE]**. All'aggiornamento da una policy per rotta, le vecchie valgono finché non sono tolte **[DEDOTTO]**.
- Con `mergeType`, il filtro prende il nome della madre solo se la figlia non ha `extAuth` ([securitypolicy.go#L3327](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/securitypolicy.go#L3327)). Senza madre vale la figlia da sola ([#L626-L632](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/securitypolicy.go#L626-L632)) **[CODICE]**.
- **Lo stato di una policy elenca al più 16 padri** ([policy.go#L368-L395](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/status/policy.go#L368-L395)), e per le rotte di Varco il padre è il `ListenerSet` ([securitypolicy.go#L517-L520](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/securitypolicy.go#L517-L520)) **[CODICE]**. Oltre 16 host Varco non vede l'esito di tutti; quelli non accettati sono tenuti per primi ([#L428-L437](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/status/policy.go#L428-L437)) **[CODICE]**. Oggi [`status.go`](../../internal/driver/envoygateway/status.go) giudica tutti i padri insieme: l'errore di un host sembrerebbe di tutti **[DEDOTTO]**.

### 3.2 Riconoscere l'API

- `includeRouteMetadata` manda tipo, nome e namespace della rotta scelta ([ext_auth_types.go#L70-L92](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/ext_auth_types.go#L70-L92)), dalla 1.8 ([note](https://github.com/envoyproxy/gateway/blob/v1.10.1/release-notes/v1.8.0.yaml#L51)) **[DOC]**. Il nome è quello della `HTTPRoute` ([route.go#L2378-L2395](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/route.go#L2378-L2395)), ed Envoy lo legge dalla rotta, non dalla richiesta ([ext_authz.cc#L480-L485](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/http/ext_authz/ext_authz.cc#L480-L485)) **[CODICE]**. Le due regole del cancello stanno nella stessa `HTTPRoute`, quindi danno lo stesso nome **[DEDOTTO]**.
- **Con un servizio HTTP non arriva**: finisce nella `CheckRequest`, da cui il client HTTP prende solo gli header ([ext_authz_http_impl.cc#L327-L346](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/common/ext_authz/ext_authz_http_impl.cc#L327-L346)) **[CODICE]**. Envoy Gateway accetta il campo anche con `http`, senza avviso **[DEDOTTO]**.
- In gRPC, `headersToExtAuth` limita gli header, che altrimenti arrivano tutti ([ext_auth_types.go#L24-L38](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/ext_auth_types.go#L24-L38)) **[DOC]**. Il percorso con la query arriva comunque ([check_request_utils.cc#L133-L137](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/common/ext_authz/check_request_utils.cc#L133-L137)) **[CODICE]**. L'header del cancello va mandato con `append: false`, così sostituisce quello del chiamante ([ext_authz_grpc_impl.cc#L19-L29](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/common/ext_authz/ext_authz_grpc_impl.cc#L19-L29)) **[CODICE]**.
- `Host` e percorso arrivano sempre al servizio HTTP ([check_request_utils.cc#L303-L313](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/common/ext_authz/check_request_utils.cc#L303-L313)); con `path` il percorso originale segue il prefisso. Envoy lo normalizza prima dei filtri ([listener.go#L397-L400](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/listener.go#L397-L400)) e ignora la porta nell'host ([translator.go#L720-L723](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/translator.go#L720-L723)) **[CODICE]**. Il Verificatore deve fare lo stesso.
- Il nome di un `ListenerSet` comprende il `Gateway` ([resources.go#L58-L61](../../internal/controller/resources.go)), e un cambio di `Gateway` tiene due Versioni **[CODICE]**: possono avere lo stesso host e lo stesso prefisso **[DEDOTTO]**.
- Modo 3: gli header ripetuti si sovrascrivono, resta l'ultimo ([ext_authz.cc#L829-L836](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/http/ext_authz/ext_authz.cc#L829-L836)), quindi serve un valore solo con la lista. Se gli header superano il limite Envoy rifiuta ([#L837-L842](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/extensions/filters/http/ext_authz/ext_authz.cc#L837-L842)). `headersToBackend` è un elenco di nomi esatti ([extauth.go#L217-L225](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/extauth.go#L217-L225)): un nome per API cambierebbe il filtro **[CODICE]**.
- Modo 4: gli header della `HTTPRoute` sono `RequestHeadersToAdd` della rotta ([route.go#L58](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/route.go#L58)), che Envoy applica nel router, ultimo filtro ([router.cc#L671](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/router/router.cc#L671)) **[CODICE]**.

### 3.3 Pubbliche, chiusura e segnaposto

- Il cancello non cambia: la regola verso il Backend chiede un header che dà solo il Verificatore ([resources.go, `shape`](../../internal/controller/resources.go)). Una connessione rimasta su un listener senza filtro trova il cancello chiuso, come oggi; una su un listener che ha già il filtro lo trova anche per una rotta nuova ([filter_chain_helper.cc#L18-L34](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/http/filter_chain_helper.cc#L18-L34)) **[CODICE]**.
- Etichetta e cancello stanno nello stesso oggetto: il passaggio tra Pubblica e Protetta diventa **una scrittura sola** della rotta **[DEDOTTO]**. La policy `Allow` di una Pubblica va scritta prima e resta `Conflicted` finché l'etichetta c'è; al contrario, va tolta dopo.
- Prima della rotta va scritto il `ConfigMap` delle Chiavi. Se manca, il Verificatore risponde 503 ([verifier.go, `check`](../../internal/verifier/verifier.go)) **[CODICE]**. Lì va aggiunto il valore del cancello, che oggi arriva da `pathOverride`.
- CORS non può stare in una policy comune. La `HTTPRoute` ha un filtro suo, e prevale su quello della policy ([cors.go#L137-L143](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/cors.go#L137-L143)) **[CODICE]**. Va su **tutte e due** le regole, perché la richiesta preliminare del browser arriva senza header e trova quella di rifiuto **[DEDOTTO]**.
- **La segnaposto**: una `HTTPRoute` per `ListenerSet`, con l'etichetta, che va al Verificatore e chiede un header che nessuno conosce. Se la policy comune contiene anche `authorization: Allow`, e la segnaposto un filtro CORS e un limite locale, i quattro filtri sono sempre nel listener **[DEDOTTO]**. Conta come rotta attaccata: [`releaseHosts`](../../internal/controller/lifecycle.go) non lascerebbe più l'host.

### 3.4 Che altro cambia il listener

| Evento | HTTP | HTTPS | Con la segnaposto |
|---|---|---|---|
| API Protetta nuova o tolta, oggi | Tutta la porta | Solo il suo host | Fermo |
| Prima o ultima API con CORS ([cors.go#L88](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/cors.go#L88)), con un limite ([local_ratelimit.go#L94](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/local_ratelimit.go#L94)) o Pubblica ([authorization.go#L102](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/authorization.go#L102)) | Tutta la porta | Solo il suo host | Fermo |
| Un valore di CORS o del limite che cambia | Fermo | Fermo | Fermo |
| Host nuovo | Fermo, se i filtri ci sono già | Una catena in più: gli altri restano, salvo la riga sotto | Uguale |
| Certificato che copre anche un altro host | - | Envoy Gateway spegne HTTP/2 su entrambi ([listener.go#L552-L558](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/listener.go#L552-L558)): cambia anche la catena dell'altro, una volta | Uguale |
| Certificato rinnovato, stesso `Secret` e stessi nomi | - | Fermo: nel listener c'è solo il nome del segreto ([listener.go#L1019-L1022](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/listener.go#L1019-L1022)) | Uguale |
| Certificato non valido o scaduto | - | La catena dell'host sparisce | Uguale |
| Tolto l'host più vecchio della porta | Tutta la porta, se il `Gateway` non ha lì un listener suo | Tutta la porta, idem | Uguale |
| **Nessuna replica pronta del Verificatore** | Tutta la porta, due volte: quando manca e quando torna | Ogni host con API Protette, idem | **Uguale** |
| Operatore: `ClientTrafficPolicy`, `EnvoyProxy`, aggiornamento di Envoy Gateway | Di solito tutta la porta | Idem | Uguale |

Le righe sono **[DEDOTTO]** dai fatti che seguono, salvo la prima, provata su HTTP.

- In HTTP i listener della porta condividono i filtri; in HTTPS ciascuno ha una catena ([listener.go#L340-L349](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/listener.go#L340-L349)). Envoy aggiorna le sole catene cambiate se `filter_chains` non è vuoto ([listener_impl.cc#L1210-L1240](https://github.com/envoyproxy/envoy/blob/v1.40.2/source/common/listener_manager/listener_impl.cc#L1210-L1240)) **[CODICE]**: le altre connessioni restano ([LDS](https://www.envoyproxy.io/docs/envoy/v1.40.2/configuration/listeners/lds)) **[DOC]**.
- Il listener porta il nome del primo della porta, salvo `XDSNameSchemeV2`, spento di serie ([listener.go#L260-L275](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/xds/translator/listener.go#L260-L275), [envoygateway_helpers.go#L182](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/envoygateway_helpers.go#L182)). I `ListenerSet` sono in ordine di creazione ([resource.go#L287-L296](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/resource/resource.go#L287-L296)) **[CODICE]**: uno nuovo va in fondo, togliere il primo cambia il nome.
- Senza repliche pronte `extAuth` dà errore, la rotta risponde 500 e la sua parte `ExtAuth` resta vuota ([securitypolicy.go#L3304-L3307](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/securitypolicy.go#L3304-L3307), [#L1367-L1376](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/securitypolicy.go#L1367-L1376), [#L1518-L1561](https://github.com/envoyproxy/gateway/blob/v1.10.1/internal/gatewayapi/securitypolicy.go#L1518-L1561)) **[CODICE]**. Quindi il filtro esce dal listener, e vi rientra dopo **[DEDOTTO]**. Vale già oggi. Nessuna segnaposto lo evita, perché usa la stessa policy; lo evita solo avere sempre una replica pronta. Al ritorno, chi è connesso da prima trova il cancello chiuso.

### 3.5 Quanto costa un errore

| Errore | Una per API | Una sola |
|---|---|---|
| Policy non valida | 500 su quell'API | 500 su **tutte** |
| Policy cancellata | 403 dalla riserva su quell'API | 403 su tutte con A, 503 dal cancello con B; e il listener cambia due volte |
| Policy altrui più vecchia sullo stesso bersaglio | Prende quella rotta | Con A prende una rotta; con B un host intero |
| Errore nel riconoscere l'API | Non esiste: la dice la policy | 503 con una Chiave valida |
| Verificatore fermo | Tutte chiuse | Tutte chiuse |
| `failOpen: true` messo per errore, e Verificatore fermo | Il cancello chiude: 503 | Uguale, su tutte |

Tutto **[DEDOTTO]** da [`conflicts.go`](../../internal/driver/envoygateway/conflicts.go), dal cancello e dai punti sopra. In nessuna riga risponde un'API Protetta senza Chiave. Ciò che oggi può farlo (`ClientTrafficPolicy` che scrive l'header, `EnvoyPatchPolicy`) non cambia.

In più, con una sola policy `Enforced` non può più leggere da `pathOverride` per quale rotta vale: deve controllare la policy comune, l'etichetta e il cancello della rotta.

## 4. Che cosa può dire solo un cluster

Su k3d, una replica del proxy, Envoy Gateway 1.10.1. In ogni prova: `listener_manager.listener_modified` e `listener_in_place_updated` prima e dopo, un WebSocket aperto su un'**altra** API, richieste senza Chiave di continuo. **Un solo 200 senza Chiave ferma tutto.**

| # | Prova | Atteso |
|---|---|---|
| 1 | Modo A con la segnaposto; 10 API Protette aggiunte e 10 tolte, anche la prima e l'ultima | Contatori fermi, WebSocket vivo dopo 120 secondi |
| 2 | gRPC con `includeRouteMetadata`: nome ricevuto su una rotta con cancello, con `Host` con porta, percorsi `//`, `%2F`, `..`, e un `x-varco-pass` inventato | Sempre il nome della rotta scelta da Envoy; 401 senza Chiave |
| 3 | Chiave di X verso Y, e un Verificatore che sbaglia rotta apposta | 401; poi 503. Mai 200 |
| 4 | 200 connessioni aperte prima della segnaposto e 200 dopo, usate una volta senza Chiave su un'API nuova | 503 le prime, 401 le seconde |
| 5 | Da Pubblica a Protetta e ritorno, 20 volte, su connessioni già aperte | Contatori fermi. Verso Protetta nessun 200 senza Chiave dopo il primo 401 |
| 6 | Prima API con CORS, con limite e Pubblica, con e senza segnaposto | Contatori fermi con; +1 ciascuna senza |
| 7 | Verificatore a 0 repliche, poi di nuovo 2 | Contatori +2, WebSocket chiuso entro 60 secondi: conferma la riga nuova di 3.4 |
| 8 | HTTPS: host nuovo con certificato suo, poi con uno che copre anche il primo; rinnovo; tolto l'host più vecchio | Altri host intatti; WebSocket del primo chiuso; fermo; chiusi tutti |
| 9 | Policy comune cancellata a forza, poi rimessa | 403 a tutti, poi di nuovo 401 e 200. Mai 200 senza Chiave |
| 10 | 17 host sotto la stessa policy | 16 padri nello stato e la condizione `Aggregated` |
| 11 | Aggiornamento da una policy per API a una sola, sotto carico | Il listener cambia una volta o poche; nessun 200 senza Chiave |
| 12 | gRPC: una replica del Verificatore uccisa, e latenza contro HTTP | Da vedere: il ripetere su `5xx` potrebbe non valere per gli errori gRPC |
