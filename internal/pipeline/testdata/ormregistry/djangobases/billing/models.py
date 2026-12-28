from django.db import models
from shop.models import Order


class PaidOrder(Order):
    class Meta:
        proxy = True


class Refund(Order):
    reason = models.TextField()
