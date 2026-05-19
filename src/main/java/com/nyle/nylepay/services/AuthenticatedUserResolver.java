package com.nyle.nylepay.services;

import com.nyle.nylepay.models.Merchant;
import com.nyle.nylepay.models.User;
import com.nyle.nylepay.repositories.UserRepository;
import org.springframework.security.core.Authentication;
import org.springframework.stereotype.Service;

@Service
public class AuthenticatedUserResolver {

    private final UserRepository userRepository;

    public AuthenticatedUserResolver(UserRepository userRepository) {
        this.userRepository = userRepository;
    }

    public Long resolveUserId(Authentication auth) {
        return resolveUser(auth).getId();
    }

    public User resolveUser(Authentication auth) {
        if (auth == null || !auth.isAuthenticated()) {
            throw new RuntimeException("Not authenticated");
        }

        if (auth.getPrincipal() instanceof Merchant merchant) {
            return userRepository.findById(merchant.getUserId())
                    .orElseThrow(() -> new RuntimeException("Authenticated merchant user not found"));
        }

        String principal = auth.getName();
        if (principal == null || principal.isBlank()) {
            throw new RuntimeException("Authenticated user principal is missing");
        }

        return userRepository.findByEmail(principal)
                .or(() -> {
                    try {
                        return userRepository.findById(Long.parseLong(principal));
                    } catch (NumberFormatException e) {
                        return java.util.Optional.empty();
                    }
                })
                .orElseThrow(() -> new RuntimeException("Authenticated user profile not found"));
    }
}
