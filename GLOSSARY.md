# Varco

Vocabolario del pannello che gestisce API esposte tramite la Gateway API di Kubernetes.

## Language

Nell'interfaccia, in inglese: API, Backend, Consumer, Key, Access, Draft (Bozza), Deploy, Withdraw (Ritiro), Pending changes (Modifiche in sospeso), Discard changes (Annulla modifiche), Duplicate (Duplica), Environment (Ambiente), Promote (Promuovi), Waiting (In attesa), Withdrawing (Ritiro in corso), Revoking (Revoca in corso), Expired (Scaduta), Replace (Sostituisci), Ready (Pronta), Error (Errore), Protected (Protetta), Public (Pubblica), Warning (Avviso), History (Storico).

**API**:
Un host più un prefisso di percorso, esposto su un Gateway, che inoltra a un solo Backend. È Protetta o Pubblica.
_Avoid_: servizio, rotta, endpoint

**Backend**:
La destinazione di un'API: un servizio interno al cluster oppure un host esterno (nome o indirizzo IPv4 e porta, TLS acceso salvo scelta contraria). Per un host esterno Varco non conserva né invia credenziali: né verso l'host né chiavi di fornitori. Lo offre solo un driver con la capacità «backend esterni» (`agentgateway`); con un driver senza, il deploy è rifiutato.
_Avoid_: upstream, servizio

**Bozza**:
Un'API salvata ma non ancora esposta.

**Deploy**:
L'azione con cui l'Operatore rende esposta un'API in Bozza, o rende attive le Modifiche in sospeso. Dopo, l'API è Deployata.
_Avoid_: pubblicare (confonde con API Pubblica)

**Ritiro**:
L'azione con cui l'Operatore toglie dall'esposizione un'API Deployata, che torna in Bozza.
_Avoid_: spegnere, disattivare

**Duplicazione**:
L'azione con cui l'Operatore crea una nuova Bozza dalle impostazioni salvate di un'altra API. La nuova è sempre Protetta, senza prefisso di percorso e senza Accessi, e da quel momento le due API sono indipendenti. Nell'interfaccia: Duplicate.
_Avoid_: clone, copia, modello

**Ambiente**:
Un gruppo di Gateway con un nome, per esempio staging o produzione. Un Gateway appartiene a un solo Ambiente, e un'API è nell'Ambiente del suo Gateway. Gli Ambienti hanno un ordine, quello della Promozione. Sono facoltativi.
_Avoid_: stage, spazio, cluster

**Promozione**:
L'azione con cui l'Operatore copia ciò che è Deployato di un'API Pronta nella Bozza di un'API dell'Ambiente successivo. Non copia ciò che appartiene a un Ambiente: host, Backend, origini del browser, Accessi, Chiavi. Le due API restano legate: la Promozione seguente va alla stessa. Nell'interfaccia: Promote.
_Avoid_: rilascio, Deploy (che resta da fare)

**Versione**:
Una rotta di un'API con la sua policy e le sue Chiavi. Un Deploy che cambia Gateway, host o prefisso ne scrive una nuova accanto alla precedente: la precedente continua a rispondere (è il suo indirizzo precedente) finché la nuova non è verificata, poi viene rimossa. Un Deploy che cambia solo altro, protezione compresa, aggiorna l'unica versione.
_Avoid_: revisione, copia

**Indirizzo precedente**:
L'indirizzo della Versione che risponde ancora mentre la nuova è in preparazione. Se la preparazione fallisce resta, senza limite di tempo, finché un altro Deploy o il Ritiro non lo toglie.
_Avoid_: vecchio indirizzo

**Modifiche in sospeso**:
Le modifiche salvate su un'API Deployata e non ancora attive.

**Driver**:
La parte di Varco che conosce una specifica implementazione della Gateway API.
_Avoid_: plugin, adattatore

**Verificatore**:
Il servizio di Varco che dice a un Gateway se una Chiave è valida, per le implementazioni che non sanno farlo da sole. È separato dal pannello, e se non risponde le API Protette di quei Gateway rifiutano tutto. Tiene anche l'Ultimo uso delle Chiavi: solo per questo può stare accanto a un Gateway che le controlla da sé, le cui API non ne dipendono. Nell'interfaccia: verifier.
_Avoid_: autenticatore, proxy (il traffico non lo attraversa)

**Registratore**:
Il servizio di Varco a cui i Gateway mandano la copia delle Chiamate durante una Registrazione. Nasconde i segreti, tiene le Chiamate in memoria e le dà a ogni replica del pannello. C'è solo se la funzione è accesa, e nessuna API ne dipende. Nell'interfaccia: recorder.
_Avoid_: collettore, proxy (il traffico non lo attraversa)

**Policy altrui**:
Una risorsa dell'implementazione, non di Varco, che può prevalere sulla protezione di un'API. Varco non la modifica mai: toglie la propria rotta e mette l'API in Errore finché esiste. Prevale solo se può far passare una richiesta senza Chiave (autenticazione con chiave che non rifiuta, o riscrittura dell'intestazione prima della policy di Varco); le altre autenticazioni, la risposta diretta e le policy su una regola con nome non contano.
_Avoid_: rivale (è il nome nel codice del driver)

**Capacità**:
Una funzione che un Driver offre oppure no, per esempio le API Protette.

**Limite di richieste**:
Un tetto facoltativo di richieste al secondo o al minuto per un'API intera, Protetta o Pubblica; di default non c'è. Oltre il tetto il Gateway risponde 429. Il conteggio è dell'API, non del Consumatore. Di default ogni replica del proxy conta da sola, e con più repliche passano in tutto più richieste del tetto; se l'Operatore configura uno store il tetto è **in totale**, per tutte le repliche insieme. Una richiesta senza Chiave valida riceve 401 e non viene contata.
_Avoid_: quota (è per Consumatore, non c'è), throttling

**Certificato dell'host**:
Il certificato con cui un host HTTPS è servito, in un `Secret` nel namespace di Varco, indicato nella configurazione dell'host. Lo crea e lo rinnova l'Operatore (per esempio con cert-manager, che Varco non installa): Varco non lo emette, non lo scrive e non legge il `Secret`, ma controlla ciò che il Gateway serve (nome, date, catena, con le CA di sistema più una facoltativa). Se non è valido, tutte le API dell'host vanno in Errore (`certificateInvalid`) con rotte e policy al loro posto, e tornano Pronte da sole al controllo successivo.
_Avoid_: TLS dell'API (il certificato è dell'host, non della singola API)

**Autorità interna**:
Quella con cui Varco fa i certificati dei propri servizi chiamati dai Gateway, il Verificatore e il Registratore, così che le Chiavi e le copie delle Chiamate non viaggino in chiaro nel cluster. Li rinnova da sola; per il Verificatore l'Operatore può dare un certificato suo al suo posto. Chi chiama un'API non la incontra mai: non ha a che fare con il Certificato dell'host. Nell'interfaccia: internal authority.
_Avoid_: CA (da sola non dice di chi), certificato di Varco (non è quello del pannello né quello di un host)

**API Protetta**:
Un'API che risponde solo ai Consumatori con un Accesso. È la condizione predefinita.

**API Pubblica**:
Un'API che risponde senza Chiave, per scelta esplicita dell'Operatore.
_Avoid_: aperta

**Operatore**:
La persona che usa il pannello e configura API, Consumatori e chiavi.
_Avoid_: utente, amministratore, cliente

**Richiesta di prova**:
Una richiesta che l'Operatore invia dal pannello a un'API Deployata, nella sua configurazione attiva, per vederne la risposta. Raggiunge il Backend vero. Nell'interfaccia: Test request.
_Avoid_: prova senza Chiave (è il controllo automatico di Varco), simulazione

**Registrazione**:
Il periodo, chiesto da una persona e breve, in cui Varco raccoglie le Chiamate di un'API per mostrarle. Finisce da sola, e ne resta solo la memoria più recente. Nell'interfaccia: Record calls, Recording.
_Avoid_: log, traccia, cattura; non è lo Storico, che dice chi ha fatto cosa nel pannello

**Chiamata**:
Una richiesta arrivata a un'API e la sua risposta, viste insieme: stato, header e corpo, con i segreti nascosti. Nell'interfaccia: Call.
_Avoid_: transazione, evento; non è la Richiesta di prova, che parte dal pannello

**Avviso**:
Qualcosa da guardare su un'API Deployata o su una Chiave, per esempio un Backend senza endpoint pronti, un Certificato dell'host o una Chiave che sta per scadere. Non cambia mai lo stato: un'API Pronta resta Pronta.
_Avoid_: errore (è uno stato), allarme

**Storico**:
L'elenco delle azioni compiute dal pannello e dei login, con il loro autore. Non comprende le modifiche fatte fuori dal pannello.
_Avoid_: audit log (confonde con quello del cluster)

**Consumatore**:
Un'applicazione che chiama le API con una chiave e non entra nel pannello.
_Avoid_: client, utente, cliente

**Chiave**:
La credenziale con cui un Consumatore si fa riconoscere. Un Consumatore può averne più di una. Si può solo revocare, non riattivare; la revoca è compiuta quando la Chiave non è più accettata. Può avere una Scadenza. Può aprire le API di un solo Ambiente, scelto alla creazione, o di tutti.
_Avoid_: token, password

**Scadenza**:
Il momento, facoltativo, da cui una Chiave non è più accettata. Si può aggiungere o anticipare, mai rimandare o togliere. Una Chiave Scaduta resta nell'elenco finché qualcuno non la rimuove, e non torna mai valida.
_Avoid_: revoca (è l'azione di una persona)

**Ultimo uso**:
L'ultimo giorno in cui un Gateway ha fatto passare una richiesta con una Chiave. È solo un giorno: senza ora, senza elenco degli usi. Si dice "nessun uso visto da" un giorno, mai "mai usata"; se un Gateway non lo racconta, l'ultimo uso non è disponibile.
_Avoid_: ultimo accesso (l'Accesso è un'altra cosa), attività

**Sostituzione**:
L'azione con cui si crea una nuova Chiave al posto di un'altra dello stesso Consumatore. Funzionano entrambe finché la vecchia non è revocata o non scade. Nell'interfaccia: Replace.
_Avoid_: rotazione, rinnovo (la vecchia Chiave non si prolunga)

**Accesso**:
Il permesso dato a un Consumatore di chiamare una specifica API.
_Avoid_: sottoscrizione, abbonamento

**Sviluppatore**:
Una persona che entra nel pannello per ottenere una Chiave per un'applicazione propria. Vede solo le API che i suoi permessi mostrano, e non gestisce altro: chiede l'Accesso, e dopo l'approvazione crea e revoca le Chiavi delle proprie applicazioni. Un Operatore che può già creare Chiavi non fa richieste: crea direttamente.
_Avoid_: utente, cliente

**Richiesta di accesso**:
La domanda di uno Sviluppatore perché una sua applicazione abbia l'Accesso a un'API, con il nome dell'applicazione e un motivo facoltativo. Stati: in attesa, approvata, rifiutata, ritirata. Approvarla dà l'Accesso; la Chiave la crea poi il richiedente e solo lui ne vede il valore, mai l'approvatore.
_Avoid_: ticket, ordine

**Proprietario**:
La persona a cui appartiene un Consumatore ottenuto con una Richiesta di accesso. Gestisce le Chiavi di quel Consumatore e di nessun altro. Un Consumatore creato da un Operatore non ha proprietario.

**Tetto di Chiavi**:
Il numero massimo di Chiavi di un Consumatore che ha un proprietario, senza contare quelle revocate, in revoca o Scadute (così la nuova si crea prima di revocare la vecchia): 5 per predefinizione, e l'Operatore può alzarlo per un singolo Consumatore.
