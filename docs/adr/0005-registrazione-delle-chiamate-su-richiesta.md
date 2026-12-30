# Le chiamate si registrano solo su richiesta, e restano in memoria

Varco mostra le singole chiamate di una API, con header e corpi, solo mentre una persona lo chiede: 15 minuti al massimo, le ultime 200, in memoria. La copia la manda il Gateway a un servizio a parte di Varco, il **Registratore**, che nasconde i segreti e tiene le chiamate. Il pannello le legge da lì. Varco non sta mai sul percorso delle richieste. La funzione è spenta finché chi installa non la accende nel chart, e senza di lei il Registratore non c'è.

Le vede chi può modificare l'API, come per la richiesta di prova, e non chi può solo leggerla: i corpi possono contenere dati personali.

## Come funziona

- Il driver descrive le risorse che fanno mandare le copie, in una delle due forme che il Registratore sa leggere: log OTLP su HTTP (agentgateway) o messaggi di `ext_proc` (Envoy Gateway). Il resto è uguale per ogni Gateway.
- **agentgateway**: una policy con un access log, che c'è solo mentre si registra. L'indirizzo e il suo TLS stanno insieme in un `AgentgatewayBackend`: se sparisce non parte più niente, mentre con una `BackendTLSPolicy` cancellata le copie andrebbero in chiaro.
- **Envoy Gateway**: una `EnvoyExtensionPolicy` con `extProc` in shadow mode e `failOpen`. Envoy non aspetta risposte e nessuna chiamata dipende dal Registratore. La policy resta finché la funzione è accesa, sulle rotte che tengono fermi i listener, dove non passa traffico; una registrazione le aggiunge le rotte della sua API. Così un inizio o una fine non cambiano i listener, e le connessioni aperte non cadono.
- Tra Gateway e Registratore c'è sempre TLS, con l'autorità interna dell'[ADR 0008](0008-chiamate-a-varco-cifrate.md) e un certificato proprio. Su Envoy Gateway serve una `BackendTLSPolicy`: se manca Varco la rifà e termina subito le registrazioni.
- Il pannello legge dal Registratore con un certificato di client che ogni replica si fa da sé con l'autorità interna e tiene in memoria. Essere nel cluster non basta.
- Ogni replica del pannello fa lo stesso lavoro: guarda le risorse sui Gateway e chiede al Registratore ogni secondo. Solo un inizio aggiunge rotte, le altre volte si tolgono soltanto: così non serve un capo, e nessuna replica rimette quello che un'altra ha tolto.
- Una registrazione finisce prima del tempo se il Registratore non risponde per 2 o 3 secondi, se le risorse sul Gateway sono tolte o cambiate, se manca la cifratura, o se Varco non c'è più.
- Se il pannello sparisce, dopo 30 secondi il Registratore chiude le registrazioni e toglie da sé le rotte dalle policy che restano. Su agentgateway la fine è scritta anche nel filtro.

## Considered Options

- Registrare sempre: comodo per capire un errore già successo, scartata perché copierebbe di continuo il traffico di tutti, con un costo per il Gateway e un archivio di dati personali da governare.
- Conservare le chiamate nel database: scartata perché il database serve a sessioni e Storico (vedi 0003), e un file con i corpi delle richieste andrebbe protetto e ripulito.
- Mettere Varco, o un proxy proprio, davanti ai Backend: funzionerebbe con ogni Gateway, scartata perché un guasto di Varco fermerebbe il traffico.
- Mandare le copie al pannello, come nella 0.5.0: scartata, con più repliche ognuna avrebbe chiamate diverse.
- `ext_proc` che risponde al Gateway: scartata, rallenta le chiamate e un guasto le ferma. In shadow mode non succede.
- Una policy di `ext_proc` che c'è solo mentre si registra: scartata, il filtro entra ed esce dal listener ed Envoy chiude le connessioni aperte.
- Il log di accesso di Envoy: scartata, non contiene i corpi e si configura solo nella risorsa `EnvoyProxy`, che è dell'Operatore.
- Leggere i log dei Pod del Gateway: scartata perché metterebbe i corpi nei log del cluster, dove li leggono altri e restano.
- Una policy sulla rotta, su agentgateway: scartata perché accetta la configurazione dell'access log solo sul Gateway.
- Più repliche del Registratore: scartata, ognuna avrebbe chiamate diverse. Se cade si perdono le ultime chiamate e basta.

## Consequences

- Su agentgateway Varco scrive nel namespace del Gateway, l'unico caso. Il permesso esiste solo se la registrazione è accesa, e modifica e cancellazione valgono solo per i nomi di Varco. Su Envoy Gateway scrive solo nel proprio.
- I segreti si riconoscono dal nome dell'header o del parametro. agentgateway non li manda; Envoy manda tutto, e li nasconde il Registratore prima di tenere la chiamata. Il Verificatore fa togliere a Envoy la Chiave prima della copia. Quelli dentro un corpo non si riconoscono: il pannello lo dice prima di iniziare.
- Mentre una API è registrata agentgateway tiene una copia dei corpi di tutte le sue rotte e manda solo quelli delle API registrate: per questo il tempo è breve e le registrazioni contemporanee sono poche.
- Su Envoy Gateway la copia parte mentre la chiamata passa. Un Registratore fermo, che tiene aperta la connessione e non legge, trattiene le risposte grandi. Varco se ne accorge in 3 secondi al massimo e toglie le rotte, ma quelle già partite riprendono solo quando il cluster ha ucciso il Registratore, e il timeout della API può tagliarle prima. Il driver lo dichiara (`RecordingCanStall`) e il pannello lo dice prima di iniziare.
- Di una chiamata rifiutata con 401 Envoy copia solo la risposta: metodo e percorso si sanno, header e corpo della richiesta no, e il pannello lo dice.
- Una sola policy vale per ogni rotta o Gateway. Dove quella di Varco ne spegnerebbe una di altri, o il contrario, Varco rifiuta di registrare.
- Chi raggiunge il Registratore nel cluster può mandargli chiamate finte come se fosse Envoy, che non può mandare un segreto. Non può leggerne.
- Accendere o spegnere la funzione su Envoy Gateway cambia una volta i listener.
