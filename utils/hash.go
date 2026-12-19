package utils

import (
	"errors"
	"fmt"

	"golang.org/x/crypto/bcrypt"
)

// 密码长度限制（字节）：bcrypt 只处理前 72 字节，超长密码会被截断或报错，
// 必须在入口拒绝，避免用户以为长密码生效、实际只校验前 72 字节。
const (
	MinPasswordBytes = 6
	MaxPasswordBytes = 72
)

// ValidatePassword 校验账号密码长度（6-72 字节）。
func ValidatePassword(password string) error {
	if len(password) < MinPasswordBytes {
		return fmt.Errorf("密码至少 %d 位", MinPasswordBytes)
	}
	if len(password) > MaxPasswordBytes {
		return fmt.Errorf("密码不能超过 %d 字节", MaxPasswordBytes)
	}
	return nil
}

func HashPassword(password string) (string, error) {
	if len(password) > MaxPasswordBytes {
		return "", errors.New("密码不能超过 72 字节")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(hash), nil
}

func CheckPassword(hash, password string) bool {
	if hash == "" || len(password) > MaxPasswordBytes {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}
