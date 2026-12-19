package auth_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"mangahub/internal/backend/auth"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

func TestPasswordAndJWTLifecycle(t *testing.T) {
	hash, err := auth.HashPassword("secret123")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if err := auth.VerifyPassword(hash, "secret123"); err != nil {
		t.Fatalf("VerifyPassword valid failed: %v", err)
	}
	if err := auth.VerifyPassword(hash, "wrongpass"); err == nil {
		t.Fatal("expected error for wrong password")
	}

	mgr := auth.NewManager("test-secret", time.Hour)
	tok, err := mgr.GenerateToken("usr_1", "alice")
	if err != nil {
		t.Fatalf("GenerateToken: %v", err)
	}

	claims, err := mgr.VerifyToken(tok)
	if err != nil {
		t.Fatalf("VerifyToken: %v", err)
	}
	if claims.UserID != "usr_1" || claims.Username != "alice" {
		t.Fatalf("unexpected claims: %+v", claims)
	}

	if _, err := mgr.VerifyToken(tok + "tampered"); err == nil {
		t.Fatal("expected tampered token to fail")
	}

	// Ký trực tiếp 1 JWT có thời hạn trong quá khứ để test VerifyToken bắt lỗi hết hạn
	expiredClaims := auth.Claims{
		UserID:   "usr_1",
		Username: "alice",
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   "usr_1",
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(-time.Minute)),
		},
	}
	expiredTok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, expiredClaims).SignedString([]byte("test-secret"))
	if err != nil {
		t.Fatalf("sign expired token: %v", err)
	}
	if _, err := mgr.VerifyToken(expiredTok); err == nil {
		t.Fatal("expected expired token to fail")
	}
}

func TestAuthAndAdminMiddlewares(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mgr := auth.NewManager("test-secret", time.Hour)
	tok, _ := mgr.GenerateToken("usr_1", "alice")

	r := gin.New()
	r.GET("/protected", mgr.RequireAuth(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"user_id": c.GetString("user_id")})
	})
	r.POST("/admin", auth.RequireAdmin("admin-secret"), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	w := httptest.NewRecorder()
	req, _ := http.NewRequest(http.MethodGet, "/protected", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", w.Code)
	}

	w = httptest.NewRecorder()
	req, _ = http.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	w = httptest.NewRecorder()
	req, _ = http.NewRequest(http.MethodPost, "/admin", nil)
	req.Header.Set("X-Admin-Token", "wrong")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", w.Code)
	}
}
