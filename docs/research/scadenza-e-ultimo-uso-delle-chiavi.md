# Scadenza e ultimo uso delle Chiavi

Se ogni Gateway può far valere la Scadenza di una Chiave, e dire quando è stata usata, senza Varco acceso. Data: 2026-12-26. Ticket: [#79](https://github.com/mattia33011/varcogateway/issues/79); la decisione è in [#84](https://github.com/mattia33011/varcogateway/issues/84).

**Metodo.** Codice di Varco al commit `9ac1f71`, sorgenti di agentgateway `v1.8.1` ed Envoy Gateway `v1.10.1`, documentazione ufficiale. **In questa ricerca niente è stato provato su un cluster.** Le prove già fatte sono citate con il loro ticket.

- **[CODICE]** letto nei sorgenti
- **[DOC]** scritto nella documentazione
- **[DEDOTTO]** ricavato, non verificato

## 1. Risposte

1. **Envoy Gateway.** La Scadenza richiede poco: Varco scrive la data accanto all'hash, il Verificatore la confronta con l'orologio. Nessun permesso nuovo. L'ultimo uso il Verificatore lo vede già; manca solo dove conservarlo, perché oggi non scrive nulla.
2. **agentgateway, Scadenza.** Non c'è un campo apposito, ma **si può fare senza il Verificatore**: una regola `authorization` confronta la data nei metadati della Chiave con l'ora della richiesta. Chi usa una Chiave scaduta riceve **403**, non 401, finché Varco non toglie l'hash.
3. **agentgateway, ultimo uso.** Nessun dato pronto. Metriche, access log e `extAuth` possono dire **il nome** della Chiave, mai il valore, se Varco scrive il nome nei metadati. Le prime due si configurano sull'intero Gateway, `extAuth` sulla singola rotta.
4. **agentgateway che chiede al Verificatore.** Per la Scadenza non serve. Serve per il limite condiviso, e allora l'ultimo uso arriva con la stessa domanda. Con `FailOpen` le API Protette non ne dipendono: `apiKeyAuthentication` resta il controllo.
5. **Precisione.** Kubernetes si ferma al giorno, GitLab a 10 minuti. Per decidere se revocare una Chiave basta il giorno **[DEDOTTO]**. Una Chiave può ricondurre a una persona: più il dato è fine, più racconta le sue abitudini.

**Resta comunque un limite:** una Scadenza aggiunta o anticipata con `kubectl` mentre Varco è spento non arriva a nessun Gateway, perché è Varco a scrivere il `ConfigMap` **[DEDOTTO]**.

## 2. Envoy Gateway

| | Scadenza | Ultimo uso |
|---|---|---|
| Chi lo sa | il Verificatore, a ogni richiesta | il Verificatore, a ogni richiesta |
| Che cosa manca | la data nel `ConfigMap` e il confronto | tenere nome e ora in memoria, e portarli fuori |
| Permessi nuovi | nessuno | dipende da dove si scrive (sezione 4) |
| Più repliche | ognuna decide da sola, con il proprio orologio | ognuna vede una parte: vale l'ora più recente |
| Varco spento | vale | si raccoglie; se si conserva dipende dalla strada |
| Risposta a chi chiama | 401, come oggi | nessun cambiamento |
| Latenza | un confronto in memoria **[DEDOTTO]** | una scrittura in memoria; mai una scrittura nel cluster dentro la richiesta **[DEDOTTO]** |

## 3. agentgateway

### Scadenza

| | Oggi | Regola `authorization` | Verificatore |
|---|---|---|---|
| Varco spento | la Chiave scaduta passa | rifiutata | rifiutata |
| Risposta | 401 dopo la rimozione dell'hash | 403 `authorization failed`, poi 401 | quella scelta da Varco |
| Dipendenza nuova | nessuna | nessuna | il Verificatore, e **deve** essere `FailClosed` |
| Latenza | nessuna | un'espressione nel proxy, non misurata | una chiamata in rete per richiesta |
| Se si sbaglia o manca | | `Require` rifiuta | rifiuta tutto |

### Ultimo uso

| | Etichetta nelle metriche | Access log OTLP | `extAuth` verso il Verificatore | Limite `global` verso il Verificatore |
|---|---|---|---|---|
| Dove si configura | sul Gateway | sul Gateway | sulla rotta | sulla rotta |
| Vale per | tutte le metriche di tutte le rotte | tutte le rotte, con filtro | una API | una API |
| Contrasto con altri | una sola configurazione per Gateway | una sola: **anche con la Registrazione** | le altre policy della rotta | come `extAuth` |
| Serve | Prometheus, che è facoltativo | Varco o il Verificatore in ascolto | il Verificatore | il Verificatore, con gRPC |
| Costo | una serie per Chiave, per ogni combinazione di etichette | un messaggio per richiesta | una chiamata per richiesta, o una ogni tanto con la cache | una chiamata per richiesta |
| Destinatario fermo | dato perso | dato perso, chiamate salve **[DEDOTTO]** | con `FailOpen` chiamate salve, dopo l'attesa | come `extAuth` |
| Valore della Chiave | non esce | non esce | non esce | non esce |

### Che cosa darebbe chiedere al Verificatore

| | Dà | Costa |
|---|---|---|
| Scadenza | niente in più della regola `authorization`, tranne il 401 | le API Protette dipenderebbero dal Verificatore |
| Ultimo uso | sì, con lo stesso meccanismo per i due driver | una chiamata; con la cache una ogni tanto per Chiave e per replica |
| Limite condiviso | sì, provato in [#76](https://github.com/mattia33011/varcogateway/issues/76) | una chiamata per **ogni** richiesta: qui la cache non si può usare |

La latenza misurata del Verificatore è di circa 0,1 ms sulla mediana a 1.000 richieste al secondo e 0,3 ms a 100, su Envoy Gateway e un solo nodo ([#68](https://github.com/mattia33011/varcogateway/issues/68)). Su agentgateway non è misurata. Con il Verificatore bloccato e `FailOpen`, l'attesa è stata di 2 s in HTTP e 10 s in gRPC; con `requestTimeout: 250ms`, 0,26 s ([#76](https://github.com/mattia33011/varcogateway/issues/76)).

## 4. Dove conservare l'ultimo uso

Tutta la tabella è **[DEDOTTO]** dal codice della sezione 5.

| Strada | Permessi del Verificatore | Varco spento | Attenzione |
|---|---|---|---|
| A. `status` della `Key`, scritto dal Verificatore | `keys`: `get`, `list`, `watch`; `keys/status`: `patch` | si conserva | può alterare tutto lo `status`, non lo `spec`: non apre API. Il controller va cambiato (sotto) |
| B. Un `ConfigMap` | `configmaps`: `create`, `patch` | si conserva | **da scartare**: chi scrive i `ConfigMap` del namespace può aggiungere hash e aprire le API |
| C. Varco lo chiede a ogni replica | nessuno | resta in memoria: si perde se il Verificatore riparte | va protetta la porta, e trovata ogni replica, non solo il `Service` |
| D. Il Verificatore lo manda a Varco | nessuno | come C, se riprova | serve un segreto condiviso, come il percorso segreto della Registrazione |
| E. L'archivio del limite condiviso | nessuno nel cluster | si conserva quanto l'archivio | l'archivio è facoltativo: non può essere l'unica strada |

**Quanto spesso.** Ogni replica tiene l'ora in memoria e scrive solo quando il valore salvato è più vecchio della precisione scelta. Con precisione di un giorno è circa una scrittura al giorno per Chiave usata, più qualche doppione tra repliche. Chi scrive deve tenere il valore più recente. Alla chiusura va scritto ciò che manca; un arresto brusco perde al massimo ciò che non era ancora scritto.

**Che cosa cambiare per A o per C e D salvati nello `status`:**

- `reportKey` riscrive lo `status` intero con due soli campi: cancellerebbe l'ultimo uso ([consumers.go](https://github.com/mattia33011/varcogateway/blob/9ac1f71/internal/controller/consumers.go#L211-L218)) **[CODICE]**.
- Ogni modifica di una `Key` risveglia i controller di Chiavi, Consumatori e API, che lavorano uno alla volta e senza filtri ([run.go](https://github.com/mattia33011/varcogateway/blob/9ac1f71/internal/controller/run.go#L103-L111), [run.go](https://github.com/mattia33011/varcogateway/blob/9ac1f71/internal/controller/run.go#L305-L330)) **[CODICE]**. Scrivere ogni minuto, con molte Chiavi, sarebbe un carico continuo **[DEDOTTO]**.

## 5. Prove: Varco

- L'interfaccia dei driver conosce della Chiave nome, Consumatore e hash, non la Scadenza ([driver.go](https://github.com/mattia33011/varcogateway/blob/9ac1f71/internal/driver/driver.go#L149-L155)) **[CODICE]**.
- Il controller toglie le Chiavi scadute quando prepara il `ConfigMap` ([keys.go](https://github.com/mattia33011/varcogateway/blob/9ac1f71/internal/controller/keys.go#L52-L58)). È il motivo del limite di oggi **[CODICE]**.
- Ogni voce del `ConfigMap` ha per nome quello della Chiave e contiene `keyHash` e `metadata.consumer` ([keysmap.go](https://github.com/mattia33011/varcogateway/blob/9ac1f71/internal/driver/keysmap/keysmap.go#L47-L73)) **[CODICE]**. Il posto per la data c'è già: `metadata.expiresAt`, testo RFC 3339, letto da entrambi i Gateway **[DEDOTTO]**.
- Il Verificatore tiene per ogni rotta solo l'insieme degli hash: perde il nome della Chiave ([verifier.go](https://github.com/mattia33011/varcogateway/blob/9ac1f71/internal/verifier/verifier.go#L46-L52), [keysmap.go](https://github.com/mattia33011/varcogateway/blob/9ac1f71/internal/driver/keysmap/keysmap.go#L85-L96)) **[CODICE]**. Va tenuta la voce intera.
- Un Verificatore di oggi ignora un metadato in più; uno nuovo con un `ConfigMap` vecchio si comporta come oggi. Una data illeggibile deve valere come rifiuto **[DEDOTTO]**.
- Il Verificatore può solo leggere i `ConfigMap` ([verifier.yaml](https://github.com/mattia33011/varcogateway/blob/9ac1f71/deploy/chart/templates/verifier.yaml#L17-L30)), e l'[ADR 0007](../adr/0007-verificatore-per-envoy-gateway.md) dice che non scrive nulla e non registra le richieste **[CODICE]**. L'ultimo uso, per qualunque strada, cambia quella frase.
- Il nome di una Chiave è casuale (`key-` e 16 caratteri) e non dice nulla del valore ([keys.go](https://github.com/mattia33011/varcogateway/blob/9ac1f71/internal/httpapi/keys.go#L59-L63)) **[CODICE]**. Una Chiave fatta con `kubectl` può avere un nome parlante.

## 6. Prove: agentgateway

### Scadenza

- Una voce ha solo `key`, `keyHash` e `metadata`: **nessuna scadenza** ([traffic_plugin.go](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/plugins/traffic_plugin.go#L1000-L1004)). Il controllo cerca l'hash e basta ([apikey.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/http/apikey.rs#L377-L395)) **[CODICE]**. La guida non ne parla ([API key](https://agentgateway.dev/docs/kubernetes/latest/documentation/security/extauth/apikey/)) **[DOC]**.
- I metadati sono JSON libero, leggibile da altre policy; l'esempio ufficiale è `apiKey.group == 'sales'` ([tipi](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L1532-L1540)) **[DOC]**.
- L'ora di inizio della richiesta è `request.startTime`, messa prima delle policy ([httpproxy.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/httpproxy.rs#L771-L773)) e presente come data nelle espressioni ([prova](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/cel/types_test.rs#L326-L334)). `timestamp()` legge RFC 3339 ([functions.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/cel-fork/cel/src/functions.rs#L522-L548)) **[CODICE]**. Varco usa già lo stesso confronto per far finire una Registrazione ([recording.go](https://github.com/mattia33011/varcogateway/blob/9ac1f71/internal/driver/agentgateway/recording.go#L26-L32)) **[CODICE]**.
- Ordine: CORS, Chiave, `extAuth`, `authorization`, limite locale, limite globale ([httpproxy.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/httpproxy.rs#L251-L338)) **[CODICE]**. Una Chiave scaduta non consuma il limite locale o globale; con `extAuth` arriva invece al Verificatore prima di essere rifiutata **[DEDOTTO]**.
- Un errore nell'espressione vale falso ([types.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/cel/types.rs#L816-L831)). Con `Require` quindi rifiuta; con `Deny` lascia passare, e la documentazione lo sconsiglia ([rbac.go](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/rbac.go#L4-L24)) **[CODICE] [DOC]**.
- Le regole `authorization` di policy diverse si sommano ([tipi](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L1126-L1131)) **[DOC]**. Un `Allow` altrui non scavalca un `Require` ([authorization.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/http/authorization.rs#L254-L274)) **[CODICE]**.
- **Eccezione:** una policy altrui sul Gateway o sul `ListenerSet`, con `authorization` e `inheritance: Override`, esclude le regole della rotta ([binds.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/store/binds.rs#L1097-L1102)) **[CODICE]**. La Scadenza tornerebbe a dipendere da Varco; la Chiave resterebbe obbligatoria **[DEDOTTO]**.
- Il rifiuto è 403, corpo `authorization failed`, motivo `Authorization` nelle metriche ([mod.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/mod.rs#L75-L79), [L485](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/mod.rs#L485-L487), [L579](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/proxy/mod.rs#L579-L581)) **[CODICE]**. Il pannello conta come rifiuto della Chiave solo `APIKeyAuth` ([agentgateway.go](https://github.com/mattia33011/varcogateway/blob/9ac1f71/internal/driver/agentgateway/agentgateway.go#L113-L120)), e la guida promette 401 ([using-varco](../using-varco.md#call-an-api)): vanno aggiornati **[DEDOTTO]**.

La regola, da provare **[DEDOTTO]**:

```yaml
traffic:
  authorization:
    action: Require
    policy:
      matchExpressions:
        - '!has(apiKey.expiresAt) || timestamp(request.startTime) < timestamp(apiKey.expiresAt)'
```

`!has(...)` serve alle Chiavi senza Scadenza e ai `ConfigMap` scritti prima dell'aggiornamento. Il rovescio: se Varco dimenticasse la data, la Chiave passerebbe, come oggi.

### Ultimo uso

- Il nome della voce del `ConfigMap` non arriva al proxy, che riceve solo hash e metadati ([traffic_plugin.go](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/pkg/agentgateway/plugins/traffic_plugin.go#L1117-L1121)) **[CODICE]**. Serve `metadata.name`. Oggi si può sapere solo il Consumatore, che la Registrazione già mostra.
- `apiKey.key` è oscurato, ma `apiKey.key.unredacted()` dà il valore ([cel.md](https://github.com/agentgateway/agentgateway/blob/v1.8.1/schema/cel.md?plain=1#L51-L53)) **[DOC]**. Varco non deve mai scriverlo.
- **Metriche.** Le etichette di base non hanno la Chiave ([metrics.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/telemetry/metrics.rs#L98-L112)) **[CODICE]**. Si possono aggiungere con un'espressione, a **tutte** le metriche; la documentazione avverte del costo di molti valori diversi ([tipi](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L3812-L3828)) **[DOC]**.
- **Access log.** `agw.api_key.name` esiste già, preso da `metadata.name`, ma solo nei log salvati in un database ([log.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/telemetry/log.rs#L2406-L2423)). Negli altri va aggiunto con un'espressione **[CODICE]**.
- Metriche e access log stanno in `frontend`, che punta solo a un Gateway ([tipi](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L62-L63)) **[DOC]**, e per ognuno vale una sola policy ([binds.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/store/binds.rs#L210-L221)) **[CODICE]**. Un access log permanente occuperebbe il posto della Registrazione, o andrebbe fuso con essa, e chiederebbe sempre il permesso di scrivere accanto al Gateway, che oggi c'è solo con la Registrazione accesa ([rbac.yaml](https://github.com/mattia33011/varcogateway/blob/9ac1f71/deploy/chart/templates/rbac.yaml)) **[DEDOTTO]**.
- **`extAuth`.** Viene dopo il controllo della Chiave, che toglie l'header dalla richiesta ([apikey.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/http/apikey.rs#L415-L431)) **[CODICE]**: il Verificatore **non riceve la Chiave** **[DEDOTTO]**. Riceve il nome con `addRequestHeaders`, per esempio da `apiKey.name` ([tipi](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L3375-L3382)) **[DOC]**.
- `extAuth` ha una **cache** con chiave e durata a scelta ([tipi](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L3304-L3344)) **[DOC]**. Con chiave `apiKey.name` e durata di 10 minuti, il Verificatore è chiesto circa una volta ogni 10 minuti per Chiave e replica **[DEDOTTO]**. Una mancata risposta non entra in cache ([ext_authz.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/http/ext_authz.rs#L830-L836)) **[CODICE]**: con il Verificatore bloccato ogni richiesta aspetta il `requestTimeout` **[DEDOTTO]**.
- **Limite `global`.** I descrittori sono espressioni, quindi possono portare `apiKey.name` ([tipi](https://github.com/agentgateway/agentgateway/blob/v1.8.1/controller/api/v1alpha1/agentgateway/agentgateway_policy_types.go#L3558-L3571)) **[DOC]**. Se una fallisce, il descrittore è saltato e **il limite non si applica** ([remoteratelimit.rs](https://github.com/agentgateway/agentgateway/blob/v1.8.1/crates/agentgateway/src/http/remoteratelimit.rs#L533-L560)) **[CODICE]**: su un'API Pubblica il nome non va messo **[DEDOTTO]**.

## 7. Prove: Envoy Gateway

- `APIKeyAuth` prende le Chiavi in chiaro da un `Secret` e non ha una scadenza ([api_key_auth_types.go](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/api_key_auth_types.go#L15-L38)) **[CODICE]**. Resta scartato, come nell'ADR 0007.
- `ExtAuth` non ha una cache ([ext_auth_types.go](https://github.com/envoyproxy/gateway/blob/v1.10.1/api/v1alpha1/ext_auth_types.go#L15-L111)) **[CODICE]**: ogni richiesta arriva al Verificatore, quindi Scadenza e ultimo uso sono esatti nel punto in cui si leggono **[DEDOTTO]**.
- Aggiungere la data cambia solo il `ConfigMap`, non la `SecurityPolicy`: il listener non cambia e nessuna connessione si chiude **[DEDOTTO]**.
- Il driver chiede nuovi tentativi sui 5xx ([envoygateway.go](https://github.com/mattia33011/varcogateway/blob/9ac1f71/internal/driver/envoygateway/envoygateway.go#L235-L250)) **[CODICE]**: per l'ultimo uso una domanda ripetuta non cambia nulla.

## 8. Che cosa conta e che cosa no

Tutto **[DEDOTTO]**:

- «Usata» vuol dire accettata da un Gateway, non che il Backend abbia risposto. Con `extAuth` conta anche una richiesta poi fermata dal limite locale.
- Una connessione già aperta (WebSocket, risposta lunga) non si chiude alla Scadenza, su nessuno dei due: il controllo è all'inizio.
- La Scadenza segue l'orologio del nodo del proxy o del Verificatore, non quello di Varco.
- «Mai usata» si può dire solo da quando la raccolta è attiva. Prima è «non si sa». AWS fa la stessa distinzione.

## 9. Precisione, e che cosa dice delle persone

| Chi | Precisione | Altro |
|---|---|---|
| [Kubernetes](https://kubernetes.io/docs/reference/access-authn-authz/service-accounts-admin/), token vecchi dei ServiceAccount | **il giorno** **[DOC]**; una scrittura al giorno, saltata se la data è già quella ([legacy.go](https://github.com/kubernetes/kubernetes/blob/v1.35.0/pkg/serviceaccount/legacy.go#L183-L197)) **[CODICE]** | inutilizzati da un anno: resi non validi, poi cancellati |
| [GitLab](https://docs.gitlab.com/user/profile/personal_access_tokens/), token personali | aggiornata ogni **10 minuti** **[DOC]** | anche gli ultimi 5 indirizzi IP |
| [AWS IAM](https://docs.aws.amazon.com/IAM/latest/APIReference/API_AccessKeyLastUsed.html) | data e ora; la pagina non dice ogni quanto si aggiorna **[DOC]** | anche servizio e regione; vuoto se non usata dall'inizio della raccolta |
| [GitHub](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/token-expiration-and-revocation) | non detta in questa pagina | revoca i token non usati da un anno **[DOC]** |

- La domanda di [#62](https://github.com/mattia33011/varcogateway/issues/62) è «posso revocare questa Chiave vecchia?». Il giorno basta. Un'ora esatta serve a un'altra domanda: «la mia applicazione sta chiamando adesso?», a cui risponde il Traffico **[DEDOTTO]**.
- Un Consumatore può avere un Proprietario, e una Chiave ha `createdBy` ([key_types.go](https://github.com/mattia33011/varcogateway/blob/9ac1f71/api/v1alpha1/key_types.go#L31-L35)) **[CODICE]**. L'ultimo uso si può quindi collegare a una persona. Per la Commissione europea è personale ogni informazione su una persona identificata o identificabile ([definizione](https://commission.europa.eu/law/law-topic/data-protection/data-protection-explained_en)) **[DOC]**.
- Il GDPR chiede di limitare i dati a ciò che serve allo scopo e di non tenerli più del necessario ([art. 5](https://gdpr-info.eu/art-5-gdpr/)) **[DOC]**. In pratica: un solo valore, mai un elenco di usi; niente indirizzi IP; sparisce con la Chiave **[DEDOTTO, non è un parere legale]**.
- Per uno script lanciato a mano, un'ora esatta dice quando qualcuno lavora. Il giorno molto meno **[DEDOTTO]**.
- Nello `status` lo vede chiunque possa leggere le `Key`, anche con `kubectl` **[DEDOTTO]**.

## 10. Raccomandazione

Non decide nulla: la scelta è in [#84](https://github.com/mattia33011/varcogateway/issues/84).

1. **Scadenza:** scrivere `metadata.expiresAt` per entrambi. Il Verificatore la controlla su Envoy Gateway; una regola `Require` su agentgateway. Varco continua a togliere gli hash scaduti: è la seconda rete, e riporta il 401.
2. **Ultimo uso:** precisione di un giorno, un solo valore, nello `status` della `Key` (strada A). È l'unica strada che lo conserva a Varco spento senza un archivio e senza un permesso che apra le API.
3. **agentgateway:** ultimo uso solo quando la rotta chiede già al Verificatore, cioè con il limite condiviso, oppure con `extAuth`, `FailOpen`, cache e `requestTimeout` breve se l'Operatore lo accende. Altrimenti il pannello dice che non lo sa. Il Verificatore non diventa obbligatorio su agentgateway.
4. Non usare metriche né access log: toccano tutto il Gateway.

## 11. Prove che solo un cluster può dare

1. agentgateway: la regola `Require` con una Chiave senza Scadenza, una futura, una che scade durante la prova e una data illeggibile. **Varco spento.** Attesi 200, 200, 200 poi 403, 403.
2. agentgateway: senza Chiave o con una sbagliata resta 401, e il preflight CORS passa.
3. agentgateway: aggiungere la regola a un'API già Deployata, con richieste continue. Nessuna deve essere rifiutata o passare senza Chiave.
4. agentgateway: una policy altrui con `authorization` e `Override` sul Gateway. La Scadenza smette di valere? Varco se ne accorge?
5. Envoy Gateway: una Chiave che scade con Varco spento e due repliche del Verificatore. In quanto tempo smette ovunque?
6. Envoy Gateway: riscrivere il `ConfigMap` con la data non chiude le connessioni aperte.
7. agentgateway: `extAuth` con `apiKey.name` e la cache. Il Verificatore riceve il nome e non la Chiave? Quante domande arrivano? Che cosa succede se è fermo o bloccato?
8. agentgateway: `extAuth` insieme al limite locale e a quello `global`: ordine e conteggi.
9. La latenza su agentgateway: con la regola, con `extAuth`, con `extAuth` e cache.
10. Strada A con 1.000 Chiavi e due repliche: scritture, conflitti, giri dei controller, valore più recente.
11. Il Verificatore ucciso di colpo: quanto si perde.
