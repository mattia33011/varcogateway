# Varco

Vocabolario del pannello che gestisce API esposte tramite la Gateway API di Kubernetes.

## Language

Nell'interfaccia, in inglese: API, Backend, Consumer, Key, Access, Draft (Bozza), Deploy, Withdraw (Ritiro), Pending changes (Modifiche in sospeso), Discard changes (Annulla modifiche), Waiting (In attesa), Withdrawing (Ritiro in corso), Revoking (Revoca in corso), Ready (Pronta), Error (Errore), Protected (Protetta), Public (Pubblica), History (Storico).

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

**Policy altrui**:
Una risorsa dell'implementazione, non di Varco, che può prevalere sulla protezione di un'API. Varco non la modifica mai: toglie la propria rotta e mette l'API in Errore finché esiste. Prevale solo se può far passare una richiesta senza Chiave (autenticazione con chiave che non rifiuta, o riscrittura dell'intestazione prima della policy di Varco); le altre autenticazioni, la risposta diretta e le policy su una regola con nome non contano.
_Avoid_: rivale (è il nome nel codice del driver)

**Capacità**:
Una funzione che un Driver offre oppure no, per esempio le API Protette.

**Limite di richieste**:
Un tetto facoltativo di richieste al secondo o al minuto per un'API intera, Protetta o Pubblica; di default non c'è. Oltre il tetto il Gateway risponde 429. Il conteggio è per replica del proxy, non per Consumatore e non condiviso tra le repliche: con più repliche passano in tutto più richieste del tetto. Su agentgateway una richiesta senza Chiave valida riceve 401 e non viene contata.
_Avoid_: quota (è per Consumatore, non c'è), throttling

**Certificato dell'host**:
Il certificato con cui un host HTTPS è servito, in un `Secret` nel namespace di Varco, indicato nella configurazione dell'host. Lo crea e lo rinnova l'Operatore (per esempio con cert-manager, che Varco non installa): Varco non lo emette, non lo scrive e non legge il `Secret`, ma controlla ciò che il Gateway serve (nome, date, catena, con le CA di sistema più una facoltativa). Se non è valido, tutte le API dell'host vanno in Errore (`certificateInvalid`) con rotte e policy al loro posto, e tornano Pronte da sole al controllo successivo.
_Avoid_: TLS dell'API (il certificato è dell'host, non della singola API)

**API Protetta**:
Un'API che risponde solo ai Consumatori con un Accesso. È la condizione predefinita.

**API Pubblica**:
Un'API che risponde senza Chiave, per scelta esplicita dell'Operatore.
_Avoid_: aperta

**Operatore**:
La persona che usa il pannello e configura API, Consumatori e chiavi.
_Avoid_: utente, amministratore, cliente

**Storico**:
L'elenco delle azioni compiute dal pannello e dei login, con il loro autore. Non comprende le modifiche fatte fuori dal pannello.
_Avoid_: audit log (confonde con quello del cluster)

**Consumatore**:
Un'applicazione che chiama le API con una chiave e non entra nel pannello.
_Avoid_: client, utente, cliente

**Chiave**:
La credenziale con cui un Consumatore si fa riconoscere. Un Consumatore può averne più di una. Si può solo revocare, non riattivare; la revoca è compiuta quando la Chiave non è più accettata.
_Avoid_: token, password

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
Il numero massimo di Chiavi di un Consumatore che ha un proprietario, senza contare quelle revocate o in revoca (così la nuova si crea prima di revocare la vecchia): 5 per predefinizione, e l'Operatore può alzarlo per un singolo Consumatore.
