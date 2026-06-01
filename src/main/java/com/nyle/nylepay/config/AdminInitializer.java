package com.nyle.nylepay.config;

import com.nyle.nylepay.models.User;
import com.nyle.nylepay.repositories.UserRepository;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.boot.CommandLineRunner;
import org.springframework.security.crypto.password.PasswordEncoder;
import org.springframework.stereotype.Component;

@Component
public class AdminInitializer implements CommandLineRunner {

    private static final Logger logger = LoggerFactory.getLogger(AdminInitializer.class);

    private final UserRepository userRepository;
    private final PasswordEncoder passwordEncoder;

    @Value("${admin.email:}")
    private String adminEmail;

    @Value("${admin.password:}")
    private String adminPassword;

    @Value("${admin.full-name:Admin User}")
    private String adminFullName;

    public AdminInitializer(UserRepository userRepository, PasswordEncoder passwordEncoder) {
        this.userRepository = userRepository;
        this.passwordEncoder = passwordEncoder;
    }

    @Override
    public void run(String... args) {
        if (adminEmail == null || adminEmail.isBlank()
                || adminPassword == null || adminPassword.isBlank()) {
            logger.warn("Admin credentials not configured. Set ADMIN_EMAIL and ADMIN_PASSWORD "
                    + "environment variables to seed the admin account.");
            return;
        }

        if (adminPassword.length() < 12) {
            logger.error("ADMIN_PASSWORD must be at least 12 characters. Admin seeding skipped.");
            return;
        }

        userRepository.findByEmail(adminEmail).ifPresentOrElse(this::syncConfiguredAdmin, this::createConfiguredAdmin);
    }

    private void createConfiguredAdmin() {
        User admin = new User();
        admin.setFullName(adminFullName);
        admin.setEmail(adminEmail);
        admin.setPassword(passwordEncoder.encode(adminPassword));
        admin.setRole("ADMIN");
        admin.setAccountStatus("ACTIVE");

        userRepository.save(admin);
        logger.info("Default admin user created: {}", adminEmail);
    }

    private void syncConfiguredAdmin(User user) {
        boolean changed = false;

        if (!"ADMIN".equals(user.getRole())) {
            user.setRole("ADMIN");
            changed = true;
            logger.info("Upgraded existing user to ADMIN: {}", adminEmail);
        }

        if (!passwordEncoder.matches(adminPassword, user.getPassword())) {
            user.setPassword(passwordEncoder.encode(adminPassword));
            changed = true;
            logger.info("Synced configured admin password for: {}", adminEmail);
        }

        if (!"ACTIVE".equalsIgnoreCase(user.getAccountStatus())) {
            user.setAccountStatus("ACTIVE");
            changed = true;
            logger.info("Reactivated configured admin account: {}", adminEmail);
        }

        if (user.getFailedLoginAttempts() > 0 || user.getLockoutUntil() != null) {
            user.setFailedLoginAttempts(0);
            user.setLockoutUntil(null);
            changed = true;
            logger.info("Cleared admin login lockout state for: {}", adminEmail);
        }

        if (changed) {
            userRepository.save(user);
        }
    }
}
