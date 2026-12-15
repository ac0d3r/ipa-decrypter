package services

import (
	"github.com/ac0d3r/ipa-decrypter/internal/config"
	"github.com/ac0d3r/ipa-decrypter/internal/db"
)

// Registry wires all application services.
type Registry struct {
	Accounts *AccountService
	Tasks    *TaskService
	Versions *VersionService
	Auth     *AuthService
}

func NewRegistry(cfg config.Config, database *db.DB) *Registry {
	accounts := NewAccountService(cfg, database)
	auth := NewAuthService(cfg, database)
	tasks := NewTaskService(cfg, database, accounts)
	versions := NewVersionService(accounts)
	return &Registry{
		Accounts: accounts,
		Tasks:    tasks,
		Versions: versions,
		Auth:     auth,
	}
}
