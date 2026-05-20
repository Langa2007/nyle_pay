package com.nyle.nylepay.repositories;

import com.nyle.nylepay.models.WebhookDeliveryLog;
import org.springframework.data.domain.Page;
import org.springframework.data.domain.Pageable;
import org.springframework.data.jpa.repository.JpaRepository;
import org.springframework.data.jpa.repository.Query;
import org.springframework.data.repository.query.Param;
import org.springframework.stereotype.Repository;

import java.time.LocalDateTime;
import java.util.List;

@Repository
public interface WebhookDeliveryLogRepository extends JpaRepository<WebhookDeliveryLog, Long> {

    Page<WebhookDeliveryLog> findByMerchantId(Long merchantId, Pageable pageable);

    Page<WebhookDeliveryLog> findByStatus(String status, Pageable pageable);

    List<WebhookDeliveryLog> findByStatusAndNextRetryAtBefore(String status, LocalDateTime before);

    @Query("SELECT w FROM WebhookDeliveryLog w WHERE w.status IN ('FAILED','RETRYING') " +
           "AND w.nextRetryAt <= :now ORDER BY w.nextRetryAt ASC")
    List<WebhookDeliveryLog> findDueForRetry(@Param("now") LocalDateTime now);

    long countByMerchantIdAndStatus(Long merchantId, String status);
}
