from django.contrib.auth.models import AbstractUser
from django.db import models
from pydantic import BaseModel
from core.models import AuditBase
from core.schemas import PayloadModel


class Order(AuditBase):
    total = models.IntegerField()


class Customer(AbstractUser):
    pass


class Settings(BaseModel):
    debug: bool


class OrderPayload(PayloadModel):
    total: int
