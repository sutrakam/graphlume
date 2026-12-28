from django.db import models


class AuditBase(models.Model):
    created = models.DateTimeField()

    class Meta:
        abstract = True
