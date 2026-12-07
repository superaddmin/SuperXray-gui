package service

import (
	"errors"
	"fmt"
	"time"

	"github.com/superaddmin/SuperXray-gui/v2/database"
	"github.com/superaddmin/SuperXray-gui/v2/database/model"
	"github.com/superaddmin/SuperXray-gui/v2/logger"
	"github.com/superaddmin/SuperXray-gui/v2/util/crypto"
	ldaputil "github.com/superaddmin/SuperXray-gui/v2/util/ldap"
	"gorm.io/gorm"
)

// MaxUsernameBytes applies to newly configured panel usernames.
const MaxUsernameBytes = 256

// dummyPasswordHash mitigates username-enumeration timing differences when an account does not exist.
var dummyPasswordHash = func() string {
	h, err := crypto.HashPasswordAsBcrypt("superxray-dummy-password-for-timing")
	if err != nil {
		return "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"
	}
	return h
}()

func validateNewUsername(username string) error {
	if username == "" {
		return errors.New("username can not be empty")
	}
	if len(username) > MaxUsernameBytes {
		return fmt.Errorf("username must be at most %d bytes", MaxUsernameBytes)
	}
	return nil
}

// UserService provides business logic for user management and authentication.
// It handles user creation, login, password management, and 2FA operations.
type UserService struct {
	userRepository database.UserRepository
	settingService SettingService
}

func NewUserService(userRepository database.UserRepository, settingService SettingService) *UserService {
	return &UserService{
		userRepository: userRepository,
		settingService: settingService,
	}
}

func (s *UserService) users() database.UserRepository {
	if s.userRepository != nil {
		return s.userRepository
	}
	return database.NewRepositories(database.GetDB()).Users
}

// GetFirstUser retrieves the first user from the database.
// This is typically used for initial setup or when there's only one admin user.
func (s *UserService) GetFirstUser() (*model.User, error) {
	return s.users().First()
}

// GetUserByID retrieves a user record by ID from the database.
func (s *UserService) GetUserByID(id int) (*model.User, error) {
	return s.users().FindByID(id)
}

func (s *UserService) CheckUser(username string, password string, twoFactorCode string) (*model.User, error) {
	user, err := s.users().FindByUsername(username)
	if err == gorm.ErrRecordNotFound {
		_ = crypto.CheckPasswordHash(dummyPasswordHash, password)
		return nil, errors.New("invalid credentials")
	} else if err != nil {
		logger.Warning("check user err:", err)
		return nil, err
	}

	if !crypto.CheckPasswordHash(user.Password, password) {
		ldapEnabled, _ := s.settingService.GetLdapEnable()
		if !ldapEnabled {
			return nil, errors.New("invalid credentials")
		}

		host, _ := s.settingService.GetLdapHost()
		port, _ := s.settingService.GetLdapPort()
		useTLS, _ := s.settingService.GetLdapUseTLS()
		bindDN, _ := s.settingService.GetLdapBindDN()
		ldapPass, _ := s.settingService.GetLdapPassword()
		baseDN, _ := s.settingService.GetLdapBaseDN()
		userFilter, _ := s.settingService.GetLdapUserFilter()
		userAttr, _ := s.settingService.GetLdapUserAttr()

		cfg := ldaputil.Config{
			Host:       host,
			Port:       port,
			UseTLS:     useTLS,
			BindDN:     bindDN,
			Password:   ldapPass,
			BaseDN:     baseDN,
			UserFilter: userFilter,
			UserAttr:   userAttr,
		}
		ok, err := ldaputil.AuthenticateUser(cfg, username, password)
		if err != nil || !ok {
			return nil, errors.New("invalid credentials")
		}
	}

	twoFactorEnable, err := s.settingService.GetTwoFactorEnable()
	if err != nil {
		logger.Warning("check two factor err:", err)
		return nil, err
	}

	if twoFactorEnable {
		twoFactorToken, err := s.settingService.GetTwoFactorToken()

		if err != nil {
			logger.Warning("check two factor token err:", err)
			return nil, err
		}

		if !validTwoFactorCode(twoFactorToken, twoFactorCode, time.Now()) {
			return nil, errors.New("invalid 2fa code")
		}
	}

	return user, nil
}

func (s *UserService) UpdateUser(id int, username string, password string) error {
	if err := validateNewUsername(username); err != nil {
		return err
	}
	if password == "" {
		return errors.New("password can not be empty")
	}
	hashedPassword, err := crypto.HashPasswordAsBcrypt(password)
	if err != nil {
		return err
	}

	return s.users().UpdateCredentials(id, username, hashedPassword)
}

func (s *UserService) UpdateFirstUser(username string, password string) error {
	if err := validateNewUsername(username); err != nil {
		return err
	}
	if password == "" {
		return errors.New("password can not be empty")
	}
	hashedPassword, er := crypto.HashPasswordAsBcrypt(password)

	if er != nil {
		return er
	}

	user, err := s.users().First()
	if database.IsNotFound(err) {
		return s.users().Save(&model.User{
			Username: username,
			Password: hashedPassword,
		})
	} else if err != nil {
		return err
	}
	user.Username = username
	user.Password = hashedPassword
	return s.users().Save(user)
}
