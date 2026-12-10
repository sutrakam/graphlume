package com.pay.model

import jakarta.persistence.Column
import jakarta.persistence.Entity
import jakarta.persistence.EntityManager
import jakarta.persistence.Table
import org.springframework.data.jpa.repository.JpaRepository

@Entity
@Table(name = "invoices")
data class Invoice(
    @Column(name = "invoice_id") val id: Long,
    @Column(name = "merchant_id") val merchantId: Long,
    val status: String,
)

interface InvoiceRepository : JpaRepository<Invoice, Long> {
    fun findByMerchantId(merchantId: Long): List<Invoice>
    fun deleteByStatus(status: String)
}

class InvoiceDao(private val em: EntityManager) {
    fun load(id: Long): Invoice? {
        return em.find(Invoice::class.java, id)
    }
}
