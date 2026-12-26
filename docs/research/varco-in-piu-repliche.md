# Varco in più repliche

Che cosa lega Varco a una replica e quali vie d'uscita ci sono. Data: 2026-12-26. Ticket: [#78](https://github.com/mattia33011/varcogateway/issues/78); la decisione è in [#83](https://github.com/mattia33011/varcogateway/issues/83).

**Metodo.** Codice di `main` al commit `9ac1f71`, sorgenti delle librerie alle versioni di `go.mod` (controller-runtime `v0.25.3`, client-go `v0.37.3`, goose `v3.30.2`, modernc.org/sqlite `v1.64.0`), documentazione ufficiale. Segni: **[CODICE]** letto nei sorgenti, **[DOC]** documentato, **[DEDOTTO]** ricavato e non verificato. **[MISURA LOCALE]** è un piccolo programma sulla stessa libreria, senza cluster. **Niente è stato provato su un cluster, né su PostgreSQL.**

## 1. Risposte

1. **Che cosa lega.** Il file SQLite, il controller senza elezione, e sei stati in memoria: conferme degli stati, chiave dei login in corso, registrazioni, tre blocchi (Chiavi, Richieste di accesso, Richiesta di prova). Volume e `Recreate` ne sono la conseguenza. Le sessioni sono già nel database; gli aggiornamenti dal vivo vengono già dal cluster, tranne quelli delle registrazioni.
2. **Quale database.** PostgreSQL. Le istruzioni SQL sono dieci: otto cambiano solo nei segnaposto, due (scrittura e lettura dello Storico) un po' di più. Cambiano anche i tipi delle tabelle, e le migrazioni vogliono un blocco. Il passaggio da SQLite è una copia a Varco fermo.
3. **L'archivio Redis.** Può tenere sessioni, blocchi, avvisi e registrazioni, **non lo Storico**. Ogni login e ogni modifica scrive prima nello Storico: da solo non libera da SQLite.
4. **Elezione.** Un `Lease` nel namespace di Varco. Se il pod muore di colpo nessuno guida per **13–21 secondi**; se si ferma bene, per **0–4 secondi**. Va aggiunto il primo giro del nuovo controller.
5. **Pod diverso.** Per API, Consumatori, Chiavi e Richieste funziona già: ogni pod può osservare il cluster. Per le registrazioni no: oggi un secondo pod che parte **cancella la registrazione del primo**.

Il punto meno visibile: con la sola elezione, i pod che non guidano mostrerebbero le API Pronte come **In attesa**, perché le conferme stanno nella memoria del controller.

## 2. Che cosa lega Varco a una replica

Costo: **P** piccolo, **M** medio, **G** grande. È una stima **[DEDOTTO]**.

| Che cosa | Con due repliche, oggi | Vie d'uscita | Costo |
|---|---|---|---|
| Database SQLite: sessioni e Storico | Il file sta su un volume di un solo nodo | a) PostgreSQL facoltativo | M |
| | | b) stesso nodo, stesso volume: non regge la perdita del nodo | P, poco utile |
| Controller | Due scrivono insieme e possono dare lo stesso indirizzo a due API | a) elezione con `Lease` | P |
| | | b) controller in un Deployment suo, con elezione; pannello in una replica con SQLite | M, nessun database |
| Conferme degli stati | Chi non guida non ne ha: API «In attesa» | a) tabella nel database, scritta senza bloccare il controller | P |
| | | b) chiederle al pod che guida | M |
| | | c) un oggetto del cluster aggiornato ogni 30 s | P, più scritture nel cluster |
| Login in corso | La chiave del cookie è casuale per processo: il ritorno su un altro pod è rifiutato | a) chiave derivata da un segreto comune, per esempio quello OIDC già montato | P |
| | | b) un `Secret` in più | P, ma chiede qualcosa a chi installa |
| | | c) affinità di sessione davanti a Varco | nessuno nel codice, ma dipende da chi espone il pannello |
| Limite di Chiavi e Sostituzione | Due richieste insieme superano il limite, o sostituiscono due volte la stessa Chiave | a) blocco nel database | P |
| | | b) scrittura condizionata sul Consumatore | M |
| Richieste di accesso: numero, doppioni, nomi | Due richieste insieme superano i controlli del pannello; il controller ricontrolla il nome all'approvazione | come sopra | P |
| Una Richiesta di prova per persona | Una per pod | a) blocco con scadenza nel database; b) accettarlo | P / nessuno |
| Registrazioni | Un pod toglie la policy dell'altro; copie e letture arrivano al pod sbagliato | a) registra solo chi guida, gli altri gli inoltrano copie e letture | M |
| | | b) chiamate nell'archivio Redis, con scadenza | M, rivede l'ADR 0005 |
| | | c) chiamate in PostgreSQL | M, scartato dall'ADR 0005 |
| Avviso dal vivo delle registrazioni | Lo sente solo chi è collegato al pod che registra | a) insieme alle registrazioni; b) lasciare la rilettura ogni 5 s che c'è già | P / nessuno |
| Metriche di Varco | Ogni pod dà gli stessi valori: le somme della dashboard raddoppiano | togliere il pod prima di sommare, o darle solo da chi guida | P |
| Volume e `Recreate` | Il chart li fissa | con PostgreSQL: niente volume, `RollingUpdate`, repliche configurabili, `PodDisruptionBudget` | P |
| Prontezza e arresto | Un pod è pronto prima di avere il database, e chiude subito all'arresto | prontezza legata al database; attesa prima di chiudere, come il Verificatore | P |

**Non legano.** Controllo dei Gateway, elenco delle versioni, pulizia dello Storico, elenco delle API visibili (30 s), traffico da Prometheus: ogni pod può farli per conto suo, con qualche lettura in più **[CODICE]**. Certificati visti e «prima volta vista» servono solo al controller: chi subentra ricomincia, con un ritardo e mai con una risposta anticipata **[CODICE]**.

## 3. Prove

### 3.1 Il legame

- Il chart fissa `replicas: 1` e `Recreate`, e ne dice il motivo: SQLite su `ReadWriteOnce` e due controller sullo stesso indirizzo **[CODICE]** ([deployment.yaml](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/deploy/chart/templates/deployment.yaml#L14-L19)).
- SQLite è aperto in WAL, con una connessione **[CODICE]** ([database.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/database/database.go#L132-L150)). «All processes using a database must be on the same host computer; WAL does not work over a network filesystem» **[DOC]** ([SQLite](https://www.sqlite.org/wal.html)). Un volume `ReadWriteMany` di rete non è quindi una via **[DEDOTTO]**.
- `ReadWriteOnce` ammette più pod, ma sullo stesso nodo **[DOC]** ([Kubernetes](https://kubernetes.io/docs/concepts/storage/persistent-volumes/#access-modes)).
- `Recreate` garantisce un pod solo negli aggiornamenti. Se un pod è cancellato a mano, il sostituto parte subito, anche mentre il primo si chiude **[DOC]** ([Deployment](https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#recreate-deployment)). Due controller insieme sono quindi possibili anche oggi, per poco, se il volume lo permette **[DEDOTTO]**.
- «No leader is elected» **[CODICE]** ([run.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/controller/run.go#L67-L87)). Una riconciliazione alla volta, «or two APIs could take the same address» ([run.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/controller/run.go#L131-L134)).
- Conferme in memoria, valide 75 secondi ([panel.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/controller/panel.go#L22-L55)). Senza conferma un'API Pronta diventa In attesa ([view.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/httpapi/view.go#L31-L73)) **[CODICE]**.
- Chiave del cookie di login: casuale a ogni avvio **[CODICE]** ([pending.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/auth/pending.go#L39-L49)). Le sessioni sono cercate nel database a ogni richiesta ([auth.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/auth/auth.go#L164-L181)).
- I blocchi `requests`, `keys` e `testing` dicono nel commento «Varco runs as one replica» **[CODICE]** ([operations.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/httpapi/operations.go#L64-L73)). Il controller ricontrolla il nome di un'approvazione ([requests.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/controller/requests.go#L173-L196)).
- La dashboard usa `sum(varco_api_state…)`, `sum(varco_keys_expiring_soon…)` e simili **[CODICE]** ([varco.json](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/deploy/chart/dashboards/varco.json#L103)); ogni pod legge gli stessi oggetti dal cluster ([metrics.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/metrics/metrics.go#L87-L118)).
- `/readyz` è vero appena il server ascolta, e all'arresto la chiusura è immediata **[CODICE]** ([server.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/server/server.go#L131-L149)). Il Verificatore invece aspetta ([verifier.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/verifier/verifier.go#L190-L222)).

### 3.2 Il database

**Che cosa cambia per PostgreSQL**

| Punto | Oggi | Con PostgreSQL |
|---|---|---|
| Driver Go | `modernc.org/sqlite` | `pgx` con `database/sql`: dipendenza nuova, licenza MIT ([pgx](https://pkg.go.dev/github.com/jackc/pgx/v5/stdlib)) |
| Segnaposto | `?` | `$1`: li accetta anche SQLite, quindi il testo può essere uno solo |
| Identificativo | `LastInsertId` | `INSERT … RETURNING id`, valido per entrambi |
| Tipi | `BLOB`, `INTEGER`, `AUTOINCREMENT` | `BYTEA`, `BIGINT`, `GENERATED ALWAYS AS IDENTITY` |
| Filtro dello Storico | `? = 0 OR id < ?` | `$1` può diventare un intero a 32 bit: serve `CAST($1 AS BIGINT)` |
| Migrazioni | goose, dialetto SQLite, senza blocco | una cartella per dialetto e un blocco tra pod |
| Connessioni | una | più di una |

- `LastInsertId` è usato una volta ([history.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/history/history.go#L201-L211)); `pgx` restituisce `driver.RowsAffected`, che non lo offre **[CODICE]** ([sql.go](https://github.com/jackc/pgx/blob/v5.14.0/stdlib/sql.go#L527)).
- **[MISURA LOCALE]** con il driver in uso (SQLite 3.54.1): `$1`, `$1` ripetuto e `RETURNING id` dentro una transazione funzionano. Il driver lega `$NNN` per posizione **[CODICE]** ([conn.go](https://github.com/modernc-org/sqlite/blob/v1.64.0/conn.go#L685-L694)).
- La conversione a 32 bit e il rimedio sono **[DEDOTTO]**: da provare su PostgreSQL.
- Le tre migrazioni sono in [00001_sessions.sql](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/database/migrations/00001_sessions.sql), [00002_history.sql](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/database/migrations/00002_history.sql) e [00003_history_test_requests.sql](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/database/migrations/00003_history_test_requests.sql). Le `ALTER TABLE` della terza vanno bene così **[DEDOTTO]**.
- goose non mette blocchi se non gli si chiede; per PostgreSQL offre `NewPostgresSessionLocker`, che riprova ogni 5 s per 5 minuti **[CODICE]** ([opzioni](https://github.com/pressly/goose/blob/v3.30.2/provider_options.go#L70-L92), [postgres.go](https://github.com/pressly/goose/blob/v3.30.2/lock/postgres.go#L58-L89)).
- In un `RollingUpdate` due versioni di Varco usano lo stesso schema: ogni migrazione deve andare bene anche alla versione precedente. Oggi non serve **[DEDOTTO]**.
- **Ordine dello Storico.** Con più connessioni un identificativo più basso può comparire dopo uno più alto. Chi scorre le pagine in quel momento può saltare una riga; ricaricando la vede **[DEDOTTO]**. Restano buchi nella numerazione, innocui ([sequenze](https://www.postgresql.org/docs/current/functions-sequence.html)) **[DOC]**.
- **Blocchi.** `pg_advisory_xact_lock` si libera a fine transazione, anche se il pod muore **[DOC]** ([blocchi](https://www.postgresql.org/docs/current/explicit-locking.html#ADVISORY-LOCKS)). Blocchi di sessione e `LISTEN` non funzionano con PgBouncer in modo transazione **[DOC]** ([PgBouncer](https://www.pgbouncer.org/features.html)): le migrazioni andrebbero fatte con un collegamento diretto, o con il blocco a tabella di goose.
- PostgreSQL 15–19 sono le versioni mantenute ([versioni](https://www.postgresql.org/support/versioning/)); `pgx` 5.14 segue le stesse ([README](https://github.com/jackc/pgx/blob/v5.14.0/README.md#supported-go-and-postgresql-versions)) **[DOC]**.

**Altri database**

| | Più leggero? | Perché sì o no |
|---|---|---|
| PostgreSQL | `shared_buffers` 128 MB di norma ([doc](https://www.postgresql.org/docs/current/runtime-config-resource.html)) | SQL vicino a quello di oggi, blocchi, avvisi, servizi gestiti ovunque |
| MySQL, MariaDB | non verificato | goose li conosce, ma `$1` non vale: un secondo testo per ogni query **[DEDOTTO]** |
| rqlite | un processo solo, su SQLite | si scrive solo via HTTP, e `BEGIN`/`COMMIT` espliciti non sono ammessi ([FAQ](https://rqlite.io/docs/faq/)): lo Storico usa transazioni. Con un nodo non c'è ridondanza |

**Come passa un'installazione** **[DEDOTTO]**

1. `kubectl scale --replicas=0`: niente scrive più.
2. Un `Job` con il volume vecchio lancia un comando nuovo, per esempio `varco database copy`. Crea lo schema, rifiuta una destinazione non vuota, copia in una sola transazione conservando gli identificativi, porta avanti la sequenza con `setval`, confronta i conteggi.
3. `helm upgrade` con l'indirizzo di PostgreSQL. Il volume resta: per tornare indietro basta la configurazione vecchia, senza lo Storico scritto nel frattempo.

Le sessioni si possono non copiare: durano 8 ore, e chi è dentro rientra. Chi non vuole lo Storico salta il passo 2. Vanno adattati anche `varco sessions revoke --all`, che oggi apre il file ([main.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/cmd/varco/main.go#L264-L277)), e l'indirizzo con la password, che deve venire da un `Secret`.

### 3.3 L'archivio con il protocollo di Redis

| Che cosa | Ci può stare? | Se l'archivio riparte senza dati |
|---|---|---|
| Storico | **no** | perso: è l'unica copia |
| Sessioni | sì, con scadenza | tutti devono rientrare |
| Blocchi | sì, con scadenza | per un momento due richieste possono passare insieme |
| Avvisi dal vivo | sì | persi; il pannello rilegge da solo |
| Conferme | sì | API In attesa fino al giro dopo, 30 s al massimo |
| Registrazioni | sì, con scadenza | perse, come oggi quando Varco riparte |

- Lo Storico è scritto **prima** di ogni modifica: senza, la modifica è rifiutata ([cluster.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/history/cluster.go#L90-L100)). Vale anche per il login ([flow.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/auth/flow.go#L141-L146)) **[CODICE]**.
- Valkey di norma salva una fotografia ogni tanto (`save 3600 1 300 100 60 10000`) e non tiene il registro delle scritture (`appendonly no`) **[CODICE]** ([valkey.conf](https://github.com/valkey-io/valkey/blob/9.2.2/valkey.conf#L617)). Si possono perdere gli ultimi minuti **[DOC]** ([persistenza](https://valkey.io/topics/persistence/)).
- **Rischio di sicurezza.** Con le fotografie, un riavvio può **riportare in vita una sessione chiusa o revocata** dopo l'ultima, fino alla sua scadenza **[DEDOTTO]**.
- Con le fotografie i corpi delle Chiamate finirebbero su disco: l'ADR 0005 li vuole solo in memoria **[DEDOTTO]**.
- Un avviso Pub/Sub arriva al più una volta **[DOC]** ([Pub/Sub](https://valkey.io/topics/pubsub/)). Qui basta: il pannello rilegge comunque ogni 3–10 s ([use-api-list.ts](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/web/src/apis/use-api-list.ts#L14-L15)).
- La stessa istanza servirebbe al limite condiviso, dove perdere tutto è innocuo. Metterci le sessioni la rende necessaria per entrare **[DEDOTTO]**.

### 3.4 L'elezione

- controller-runtime la offre già: `LeaderElection`, `LeaderElectionID`, `LeaderElectionNamespace`. Predefiniti: lease 15 s, rinnovo entro 10 s, tentativi ogni 2 s **[CODICE]** ([internal.go](https://github.com/kubernetes-sigs/controller-runtime/blob/v0.25.3/pkg/manager/internal.go#L54-L57)).
- **Permessi**, nel solo namespace di Varco: `leases` (`coordination.k8s.io`) `create`, più `get` e `update` sul nome scelto **[CODICE]** ([leaselock.go](https://github.com/kubernetes/client-go/blob/v0.37.3/tools/leaderelection/resourcelock/leaselock.go#L43-L89)). Registra anche un evento: `events` `create` e `patch` sono facoltativi, senza restano righe nel log **[DEDOTTO]**.

**Quanto tempo senza guida**, con i valori predefiniti. **[MISURA LOCALE]**: 200 prove per caso con l'elezione di client-go e un API server finto in memoria.

| | Minimo | Mediana | Massimo |
|---|---|---|---|
| Il pod muore di colpo | 13,6 s | 17,3 s | 21,4 s |
| Il pod si ferma e lascia il `Lease` | 0,04 s | 1,6 s | 4,1 s |

- Dal codice il massimo teorico è circa 24 s: 15 s, più due attese fino a 4,4 s l'una **[DEDOTTO]**.
- Le cache partono prima dell'elezione, quindi chi aspetta è già caldo **[CODICE]** ([internal.go](https://github.com/kubernetes-sigs/controller-runtime/blob/v0.25.3/pkg/manager/internal.go#L445-L487)). Dopo, le API sono guardate una alla volta; quelle in Deploy aspettano di nuovo i 10 s di assestamento ([protection.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/controller/protection.go#L58-L61)) **[DEDOTTO]**.
- In quel tempo le API rispondono, ma non ci sono Deploy, revoche né Scadenze.
- **Lasciare il `Lease` all'arresto** (`LeaderElectionReleaseOnCancel`) è sicuro solo se il processo finisce subito dopo. In più, perso il `Lease`, «the binary must be exited immediately» **[DOC]** ([manager.go](https://github.com/kubernetes-sigs/controller-runtime/blob/v0.25.3/pkg/manager/manager.go#L84-L91)). Oggi `Run` invece riavvia il controller nello stesso processo dopo 10 s ([run.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/controller/run.go#L47-L65)): va cambiato.
- L'elezione non garantisce una sola guida in ogni istante **[DOC]** ([leaderelection.go](https://github.com/kubernetes/client-go/blob/v0.37.3/tools/leaderelection/leaderelection.go#L17-L20)). Il rischio resta su un pod sospeso e poi ripreso **[DEDOTTO]**.
- Il `Lease` non usa il database: il controller resta indipendente, come chiede l'ADR 0003.

### 3.5 Aggiornamenti e registrazioni

- Gli avvisi nascono dalle cache del manager ([live.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/controller/live.go#L18-L47)), che girano anche su chi non guida: API, Consumatori, Chiavi e Richieste arrivano a ogni pannello, qualunque pod risponda **[DEDOTTO]**. Non serve `LISTEN/NOTIFY`.
- Due avvisi nascono invece nel processo: una API appena confermata ([panel.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/controller/panel.go#L76-L84)) e una Chiamata arrivata ([recording.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/cmd/varco/recording.go#L34-L38)) **[CODICE]**. Li copre la rilettura, 3–10 s e 5 s ([calls.tsx](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/web/src/apis/calls.tsx#L235-L239)).
- All'arresto di un pod il flusso si chiude, il browser ne apre un altro e rilegge tutto ([live.ts](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/web/src/api/live.ts#L91-L110)) **[CODICE]**.

Registrazioni, **[CODICE]** salvo dove detto, in [recording.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/recording/recording.go):

- All'avvio un `Recorder` toglie dai Gateway ciò che non conosce ([recording.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/recording/recording.go#L295-L311)). Un secondo pod, anche solo durante un `RollingUpdate`, cancella la registrazione del primo.
- La policy è una per Gateway e contiene solo le API che quel pod sta registrando ([recording.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/recording/recording.go#L382-L393)): due pod si sovrascrivono.
- Il percorso ha un segreto per processo ([recording.go](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/internal/recording/recording.go#L160)), e il `Service` manda le copie a un pod qualsiasi ([recording.yaml](https://github.com/mattia33011/varcogateway/blob/9ac1f714b2602e9cb745251b9c82250bff395ac5/deploy/chart/templates/recording.yaml#L13-L14)): l'altro risponde 404.
- Quindi deve registrare **un pod solo per volta**. Se è chi guida, gli altri pod gli inoltrano copie, letture, avvio e fine. Serve sapere il suo indirizzo e una prova di identità tra pod, per esempio una chiave derivata dallo stesso segreto del login **[DEDOTTO]**.
- Quando chi guida cambia, la registrazione si perde: come oggi a ogni riavvio.
- Lo stesso vale per il ricevitore studiato per Envoy Gateway ([#65](https://github.com/mattia33011/varcogateway/issues/65)), se starà in Varco **[DEDOTTO]**.

## 4. Raccomandazione (non è una decisione)

1. **Due modi, niente di obbligatorio.** Senza configurazione tutto resta com'è: SQLite, volume, una replica. Con l'indirizzo di un PostgreSQL dell'Operatore: niente volume, due repliche, `RollingUpdate`. Il chart rifiuta più repliche con SQLite.
2. **Elezione sempre accesa**, anche con una replica: costa poco e chiude la sovrapposizione descritta in 3.1.
3. **In PostgreSQL**: sessioni, Storico, conferme, blocchi. Le conferme si scrivono senza fermare il controller se il database manca: il pannello, in quel caso, non funziona comunque.
4. **Chiave del login derivata** dal segreto OIDC.
5. **Registrazioni in memoria di chi guida**, con inoltro. L'ADR 0005 resta valido.
6. **Archivio Redis solo per il limite condiviso.**

Se PostgreSQL sembra troppo per 0.6.0, la via più corta è il controller in un Deployment suo, con due repliche: toglie il danno maggiore (revoche e Scadenze ferme) senza database. Il pannello resta in una replica. Servono comunque le conferme fuori dalla memoria.

L'ADR 0003 dice «una sola replica» e scarta PostgreSQL: ogni via con il database condiviso chiede di aggiornarlo.

## 5. Prove che solo un cluster può dare

1. Uccidere il pod che guida (`--force`, e nodo spento) mentre si revoca una Chiave: tempo fino al rifiuto.
2. `RollingUpdate` con richieste continue al pannello: quante falliscono, con e senza attesa all'arresto.
3. Isolare chi guida dall'API server: smette di scrivere prima che l'altro cominci?
4. Login iniziato su un pod e finito sull'altro.
5. Due richieste insieme, su due pod, per l'ultima Chiave ammessa e per lo stesso nome di applicazione.
6. Tutte le query e le migrazioni su PostgreSQL 15 e 19, con due pod che partono insieme su un database vuoto.
7. Copia di uno Storico vero da SQLite, ritorno indietro compreso.
8. PostgreSQL fermo per un minuto: il controller continua? Il pannello si riprende da solo?
9. Registrazione durante un cambio di guida e con le copie che arrivano al pod che non guida.
10. Tempo del primo giro con centinaia di API dopo un cambio di guida.
11. Aggiornamento dal chart di oggi a quello con `RollingUpdate`, e ritorno a `Recreate`.
