package com.nyle.nylepay.config;

import jakarta.servlet.FilterChain;
import jakarta.servlet.ServletException;
import jakarta.servlet.http.HttpServletRequest;
import jakarta.servlet.http.HttpServletResponse;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.core.Ordered;
import org.springframework.core.annotation.Order;
import org.springframework.stereotype.Component;
import org.springframework.web.filter.OncePerRequestFilter;

import java.io.IOException;

@Component
@Order(Ordered.HIGHEST_PRECEDENCE)
public class QuoteRequestLoggingFilter extends OncePerRequestFilter {

    private static final Logger log = LoggerFactory.getLogger(QuoteRequestLoggingFilter.class);

    @Override
    protected void doFilterInternal(HttpServletRequest request, HttpServletResponse response,
            FilterChain filterChain) throws ServletException, IOException {

        if (!"/api/routes/quote".equals(request.getRequestURI())) {
            filterChain.doFilter(request, response);
            return;
        }

        String authHeader = request.getHeader("Authorization");
        log.info("Quote request received: method={} origin={} contentType={} hasAuth={}",
                request.getMethod(),
                request.getHeader("Origin"),
                request.getContentType(),
                authHeader != null && !authHeader.isBlank());

        try {
            filterChain.doFilter(request, response);
        } finally {
            log.info("Quote request completed: method={} origin={} status={}",
                    request.getMethod(),
                    request.getHeader("Origin"),
                    response.getStatus());
        }
    }
}
