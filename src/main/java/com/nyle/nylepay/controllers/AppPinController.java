package com.nyle.nylepay.controllers;

import com.nyle.nylepay.dto.ApiResponse;
import com.nyle.nylepay.models.User;
import com.nyle.nylepay.repositories.UserRepository;
import org.springframework.http.ResponseEntity;
import org.springframework.security.core.Authentication;
import org.springframework.security.crypto.password.PasswordEncoder;
import org.springframework.web.bind.annotation.*;

import java.time.LocalDateTime;
import java.util.Map;

@RestController
@RequestMapping("/api/app-pin")
public class AppPinController {

    private final UserRepository userRepository;
    private final PasswordEncoder passwordEncoder;

    public AppPinController(UserRepository userRepository, PasswordEncoder passwordEncoder) {
        this.userRepository = userRepository;
        this.passwordEncoder = passwordEncoder;
    }

    @PostMapping("/setup")
    public ResponseEntity<ApiResponse<Map<String, Object>>> setup(
            @RequestBody Map<String, String> body,
            Authentication authentication) {
        try {
            User user = resolveUser(authentication);
            String pin = body.get("pin");
            validatePin(pin);
            user.setAppPinHash(passwordEncoder.encode(pin));
            user.setAppPinUpdatedAt(LocalDateTime.now());
            user.setAppLastUnlockAt(LocalDateTime.now());
            userRepository.save(user);
            return ResponseEntity.ok(ApiResponse.success("App PIN saved", Map.of("pinSet", true)));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    @PostMapping("/verify")
    public ResponseEntity<ApiResponse<Map<String, Object>>> verify(
            @RequestBody Map<String, String> body,
            Authentication authentication) {
        try {
            User user = resolveUser(authentication);
            String pin = body.get("pin");
            validatePin(pin);
            if (user.getAppPinHash() == null || !passwordEncoder.matches(pin, user.getAppPinHash())) {
                return ResponseEntity.status(401).body(ApiResponse.error("Invalid PIN"));
            }
            user.setAppLastUnlockAt(LocalDateTime.now());
            userRepository.save(user);
            return ResponseEntity.ok(ApiResponse.success("PIN verified", Map.of("verified", true)));
        } catch (Exception e) {
            return ResponseEntity.badRequest().body(ApiResponse.error(e.getMessage()));
        }
    }

    private void validatePin(String pin) {
        if (pin == null || !pin.matches("\\d{4}")) {
            throw new IllegalArgumentException("A valid 4 digit PIN is required");
        }
    }

    private User resolveUser(Authentication authentication) {
        if (authentication == null || authentication.getName() == null) {
            throw new IllegalArgumentException("Authentication required");
        }
        String principal = authentication.getName();
        return userRepository.findByEmail(principal)
                .or(() -> {
                    try {
                        return userRepository.findById(Long.parseLong(principal));
                    } catch (NumberFormatException e) {
                        return java.util.Optional.empty();
                    }
                })
                .orElseThrow(() -> new IllegalArgumentException("Authenticated user not found"));
    }
}
