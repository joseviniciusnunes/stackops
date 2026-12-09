// Estado compartilhado entre os módulos da SPA.
export const state = {
  editor: null,
  envEditor: null,
  currentStack: null, // nome da stack em edição (null = nova)
  stackActionInProgress: false,
  pollTimer: null,
  logOffset: 0,
  preserveTerminalOnNextRoute: false,
  ipRules: [],
  savingIPRules: false,

  loggedIn: false,
  setupRequired: false,
  setupToken: "",

  containersTimer: null,
  containersPolling: false, // true enquanto a view de containers está ativa
  containersFilter: "running", // padrão: apenas em execução
  containersLoaded: false, // controla o loading da primeira carga

  logsSource: null,
  logsReconnect: null,

  editingJobId: null,

  // cache simples para evitar requisições repetidas
  cache: {
    stacks: null,       // { data: [...], at: timestamp }
    containers: null,   // { data: [...], at: timestamp }
    volumes: null,      // { data: [...], at: timestamp }
    version: null,      // { data: {...}, at: timestamp }
  },
};
