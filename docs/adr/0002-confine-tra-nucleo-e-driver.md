# Il driver descrive le risorse, il nucleo le applica

Ogni implementazione della Gateway API protegge le rotte con risorse e stati diversi, mentre l'ordine che impedisce di esporre un'API senza Chiave deve valere per tutte. Il driver riceve lo stato desiderato di un'API, restituisce le risorse da applicare, ne traduce lo stato in un formato comune e segnala le policy altrui in conflitto. Solo il nucleo scrive nel cluster, nell'ordine sicuro, ed esegue la prova senza Chiave. I driver sono compilati nel binario.

## Considered Options

- Driver che scrive da sé e decide l'ordine: più libertà per implementazioni molto diverse, scartata perché la sicurezza andrebbe ripetuta e verificata in ogni driver.
- Plugin esterni: scartati, aggiungono un protocollo da mantenere senza che oggi ci sia un secondo autore di driver.

## Consequences

- Un'implementazione che richiede un ordine diverso obbliga a cambiare il nucleo.
- L'interfaccia prevede solo l'hash delle Chiavi: Envoy Gateway, che vuole il testo in chiaro, richiederà un passaggio in più alla creazione.

Aggiornamento 2026-12-05, dopo le prove su Envoy Gateway:

- Il driver dichiara quali risorse ne citano altre; il nucleo crea quelle citate per prime e le cancella per ultime. Su Envoy Gateway un riferimento mancante rende inutilizzabile tutta l'API.
- Un driver per Envoy Gateway richiederà un passaggio alla creazione della Chiave, che riceve il valore in chiaro e scrive un `Secret` per Chiave.

Aggiornamento 2026-12-06, dopo il driver `agentgateway` e le prove sulle policy altrui ([ricerca](../research/agentgateway.md)):

- `Rivals()` elenca i tipi di risorsa che possono prevalere su quelle generate, per esempio le policy dell'implementazione: sono un sottoinsieme di `Kinds()`, anche vuoto. Il nucleo li legge e li osserva nel namespace di Varco e in quello del Gateway, e li passa così come sono a `Conflicts` e a `Enforced`; quando ne cambia uno non di Varco riesamina ogni API. Un tipo che il driver non sa giudicare non si legge.
- `API.Labels` porta le etichette della rotta e del `ListenerSet` dell'host, come le scrive il nucleo: il driver riconosce con quelle una policy altrui che sceglie il bersaglio per etichette. Se sono `nil` non sono note e un selettore per etichette si considera riferito a questa rotta.
- Prevale una policy altrui che imposta un campo che decide chi entra (autenticazione o risposta diretta) e ha per bersaglio la rotta o il `ListenerSet` dell'host, oppure il Gateway con strategia `Override`. A parità di bersaglio e di campo vince la più vecchia; quella più nuova è ignorata. Le regole esatte sono nel driver, non nel nucleo.
- Il driver legge lo `spec` delle policy altrui, non il loro `status`. Su un pareggio l'implementazione le dichiara entrambe accettate, quindi lo stato non dice chi vince; e una policy non ancora accettata, o di una generazione precedente, agisce appena esiste. Il driver che non sa dire se una risorsa prevale la segnala: una rotta tolta per nulla si recupera cancellando la risorsa, una rotta lasciata aperta no.
- Con un conflitto il nucleo toglie la rotta, non scrive nulla per quell'API e la mette in Errore nominando la prima policy (in ordine di namespace e nome). Non tocca mai le risorse altrui. Nulla viene ricordato: la risposta viene dal cluster a ogni ciclo, e cancellata la policy l'API riparte.
- L'ordine di cancellazione per strati segue `References`: il nucleo lo registra nell'annotazione `varcogateway.dev/references` di ogni risorsa generata, così il cluster basta a ordinare le cancellazioni senza il driver né l'`Api`. Prima si cancella ciò che nessun'altra risorsa cita, poi ciò che quelle citavano.
- Contratto: `drivertest.Run` verifica che i tipi di `Rivals()` siano tra i `Kinds()`, che le risorse di Varco e un cluster vuoto non diano conflitti, e che un driver senza API Protette non abbia rivali. Un driver con API Protette deve fornire almeno un rivale che prevale e uno innocuo, e il test controlla che `Conflicts` segnali solo il primo, nomini la risorsa nel messaggio, non modifichi l'elenco ricevuto e non dipenda dal suo ordine, e che `Enforced` risponda falso mentre quel rivale prevale.

Aggiornamento 2026-12-11, dopo la prova sul cluster delle policy altrui ([ricerca](../research/agentgateway.md), sezione 10). Cambia la regola del 2026-12-06, che era stata scritta dalla documentazione:

- Decide chi entra solo `apiKeyAuthentication`. `basicAuthentication`, `jwtAuthentication`, `extAuth` e `directResponse`, su rotta, `ListenerSet` o Gateway, con o senza `Override` e in ogni modo, non fanno mai passare una richiesta senza Chiave: lasciano la rotta com'è o la chiudono di più (una Chiave valida rifiutata, un errore). Non sono più conflitti. Se una versione futura di agentgateway cambiasse il comportamento, la prova del cluster lo mostra (`TestPoliciesOfOthersOnAgentgateway`).
- Una policy in fase `PreRouting` su Gateway o `ListenerSet` con `transformation` apre la rotta, anche senza `Override`: scrive l'intestazione `Authorization` prima che la policy di Varco la legga. `extProc` ed `extAuth` nella stessa fase potrebbero fare lo stesso e sono trattati così, ma non è provato (il processore della prova non ha un server). `transformation` e `extProc` nella fase normale, e ogni autenticazione in `PreRouting`, non cambiano nulla.
- Un `sectionName` su Gateway o `ListenerSet` raggiunge le rotte di Varco solo se è il nome del listener del `ListenerSet` (`http`, `Host.Listener`): non basta il nome di un listener del Gateway. Su una `HTTPRoute` nomina una regola, e Varco non ne dà nome a nessuna, quindi una policy di regola non agisce mai su una rotta di Varco: non è un conflitto. Se Varco desse nomi alle regole, il driver andrebbe cambiato.
- Un selettore di Gateway che non corrisponde alle etichette non ha effetto, ma Varco non legge le etichette del Gateway né ne vede le modifiche (i permessi sono `get` per nome): resta un falso positivo voluto.
- Il nucleo toglie la rotta anche da una **guardia**, un secondo controller con coda propria che, a ogni evento su una risorsa rivale, legge dalle osservazioni (nessuna richiesta al cluster) e cancella la rotta delle API non Pubbliche per cui `Conflicts` riporta qualcosa. Non scrive altro: lo stato lo scrive il ciclo dell'API, che trova la rotta già tolta. Prima la rotta aspettava il ciclo, che è seriale e può durare secondi sotto carico.
- `Capabilities.RefusalBody` è il corpo del 401 del Gateway: la prova senza Chiave non prende per rifiuto un 401 con un altro corpo (un backend che risponde 401 da sé, dietro una rotta aperta). Un backend che risponde esattamente quel testo non si distingue.

Aggiornamento 2026-12-25, dopo il driver `envoy-gateway`:

- Il passaggio in chiaro alla creazione della Chiave, previsto il 2026-12-05, non si fa: le Chiavi le controlla il Verificatore ([ADR 0007](0007-verificatore-per-envoy-gateway.md)).
- `Output.Gate` chiude la rotta da sé, per un'implementazione in cui la policy e la rotta raggiungono il proxy per vie diverse. Il nucleo ne fa due regole: una con l'header del cancello e il Backend, l'altra senza, verso chi rifiuta. Il contratto controlla che un'API Pubblica non l'abbia, che sia completo, che non segua le Chiavi e che il valore non si ricavi dai nomi.
- `Capabilities.UndecidedStatus` è lo stato con cui il Gateway rifiuta tutti quando non può controllare una Chiave: la prova senza Chiave lo legge come "in attesa", non come una rotta aperta, e la rotta resta.
- `Status.Hint` dice che cosa fare di una risorsa in attesa, quando non basta aspettare.
