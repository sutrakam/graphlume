module Billing
  class ReportJob < ApplicationJob
    def perform(day)
      build(day)
    end
  end
end
